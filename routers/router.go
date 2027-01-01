package routers

import (
	"bytes"
	"html"
	"html/template"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"

	"msg.atrin.dev/mskas/handlers/socket"
	"msg.atrin.dev/mskas/helpers"
)

const (
	sessionCookie  = "Session"
	sessionLocal   = "SESSION"
	roomLocal      = "ROOMID"
	maxNameLength  = 64
	maxRoomLength  = 128
	maxRequestBody = 16 << 10
)

// Options is what the server needs to know from its environment.
type Options struct {
	Limits socket.Limits
	// SessionSecret signs logins. Empty means a random one per start.
	SessionSecret string
	// BasePath is the path prefix a proxy serves the app under, such as
	// /emsg. Without it, links are relative.
	BasePath string
}

type server struct {
	hub      *socket.Hub
	sessions *helpers.Sessions
	tpl      *template.Template
	basePath string
}

type LoginParams struct {
	Username string `json:"username"`
	RoomID   string `json:"roomid"`
}

type PageData struct {
	// Base leads from the page's URL back to the app's root.
	Base string

	IsLoggedIn bool
	Username   string
	UserID     string
	RoomID     string

	Error        bool
	ErrorMessage string
}

// NewApp builds the server. It reads templates/ and static/ from the working
// directory.
func NewApp(opts Options) (*fiber.App, error) {
	sessions, err := helpers.NewSessions(opts.SessionSecret)
	if err != nil {
		return nil, err
	}
	tpl, err := template.ParseGlob("templates/*.gohtml")
	if err != nil {
		return nil, err
	}
	s := &server{
		hub:      socket.NewHub(opts.Limits),
		sessions: sessions,
		tpl:      tpl,
		basePath: "/" + strings.Trim(opts.BasePath, "/"),
	}

	app := fiber.New(fiber.Config{
		// Without this, strings from a request point into a buffer that the
		// next request overwrites, and users and rooms get mixed up.
		Immutable:   true,
		BodyLimit:   maxRequestBody,
		ReadTimeout: 30 * time.Second,
		IdleTimeout: 75 * time.Second,
	})

	app.Get("/healthz", func(c *fiber.Ctx) error { return c.SendString("ok") })
	app.Static("/static", "./static", fiber.Static{
		// The encryption module and its loader must come from the same release.
		ModifyResponse: func(c *fiber.Ctx) error {
			c.Set(fiber.HeaderCacheControl, "no-cache")
			return nil
		},
	})
	app.Get("/", s.home)
	app.Post("/", s.login)
	app.Post("/login", s.login)
	app.Get("/chat/:roomid", s.chat)
	app.Get("/ws/:roomid", s.authorizeSocket, websocket.New(s.serveSocket))
	return app, nil
}

func (s *server) render(c *fiber.Ctx, name string, data PageData) error {
	data.Base = s.root(c)
	var page bytes.Buffer
	if err := s.tpl.ExecuteTemplate(&page, name, data); err != nil {
		log.Error("Failed to render page: ", err)
		return fiber.ErrInternalServerError
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Type("html", "utf-8")
	return c.Send(page.Bytes())
}

// root is the way from a page back to the app's root. With a known prefix it is
// absolute: after the proxy strips the prefix, /emsg and /emsg/ look the same
// here, but relative links resolve differently.
func (s *server) root(c *fiber.Ctx) string {
	if s.basePath != "/" {
		return s.basePath + "/"
	}
	if up := strings.Count(c.Path(), "/") - 1; up > 0 {
		return strings.Repeat("../", up)
	}
	return "./"
}

func (s *server) session(c *fiber.Ctx) (helpers.Session, bool) {
	return s.sessions.Open(c.Cookies(sessionCookie))
}

func validRoom(room string) bool {
	return room != "" && room != "." && room != ".." &&
		utf8.ValidString(room) && utf8.RuneCountInString(room) <= maxRoomLength
}

// roomParam returns the room in the URL. It is a copy, safe to keep.
func roomParam(c *fiber.Ctx) (string, bool) {
	room, err := url.PathUnescape(c.Params("roomid"))
	return strings.Clone(room), err == nil && validRoom(room)
}

func (s *server) login(c *fiber.Ctx) error {
	fail := func(message string) error {
		c.Status(fiber.StatusBadRequest)
		session, ok := s.session(c)
		return s.render(c, "home", PageData{
			IsLoggedIn: ok, Username: session.UserName, UserID: session.UserID,
			Error: true, ErrorMessage: message,
		})
	}

	var data LoginParams
	if err := c.BodyParser(&data); err != nil {
		return fail("Invalid request")
	}
	if data.RoomID != "" && !validRoom(data.RoomID) {
		return fail("This room ID can't be used")
	}

	session, ok := s.session(c)
	if !ok {
		if !utf8.ValidString(data.Username) || utf8.RuneCountInString(data.Username) > maxNameLength {
			return fail("This username is too long")
		}
		var token string
		var err error
		session, token, err = s.sessions.Issue(html.EscapeString(data.Username))
		if err != nil {
			log.Error("Failed to create session: ", err)
			return fiber.ErrInternalServerError
		}
		c.Cookie(&fiber.Cookie{
			Name:     sessionCookie,
			Value:    token,
			Path:     s.basePath,
			HTTPOnly: true,
			SameSite: fiber.CookieSameSiteLaxMode,
			// Only over our own TLS: on plain HTTP the browser would drop it.
			Secure: c.Context().IsTLS(),
		})
	}

	if data.RoomID != "" {
		return c.Redirect(s.root(c)+"chat/"+url.PathEscape(data.RoomID), fiber.StatusFound)
	}
	return s.render(c, "home", PageData{
		IsLoggedIn: true,
		Username:   session.UserName,
		UserID:     session.UserID,
	})
}

func (s *server) home(c *fiber.Ctx) error {
	session, ok := s.session(c)
	return s.render(c, "home", PageData{
		IsLoggedIn: ok,
		Username:   session.UserName,
		UserID:     session.UserID,
		RoomID:     c.Query("rid"),
	})
}

func (s *server) chat(c *fiber.Ctx) error {
	room, ok := roomParam(c)
	if !ok {
		return fiber.ErrBadRequest
	}
	session, ok := s.session(c)
	if !ok {
		return c.Redirect(s.root(c)+"?rid="+url.QueryEscape(room), fiber.StatusFound)
	}
	return s.render(c, "chat", PageData{
		IsLoggedIn: true,
		Username:   session.UserName,
		UserID:     session.UserID,
		RoomID:     room,
	})
}

func (s *server) authorizeSocket(c *fiber.Ctx) error {
	if !websocket.IsWebSocketUpgrade(c) {
		return fiber.ErrUpgradeRequired
	}
	session, ok := s.session(c)
	if !ok {
		return fiber.ErrUnauthorized
	}
	room, ok := roomParam(c)
	if !ok {
		return fiber.ErrBadRequest
	}
	c.Locals(roomLocal, room)
	c.Locals(sessionLocal, session)
	return c.Next()
}

func (s *server) serveSocket(ws *websocket.Conn) {
	session := ws.Locals(sessionLocal).(helpers.Session)
	s.hub.Serve(ws, socket.Identity{
		RoomID:   ws.Locals(roomLocal).(string),
		UserID:   session.UserID,
		UserName: session.UserName,
		IP:       strings.Clone(ws.IP()),
	})
}
