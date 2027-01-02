package routers

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fasthttp/websocket"

	"msg.atrin.dev/mskas/handlers/socket"
	"msg.atrin.dev/mskas/types"
)

func TestMain(m *testing.M) {
	if err := os.Chdir(".."); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func start(t *testing.T, opts Options) string {
	t.Helper()
	app, err := NewApp(opts)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	app.Server().Logger = nil
	go app.Listener(ln)
	t.Cleanup(func() { app.ShutdownWithTimeout(time.Second) })
	return "http://" + ln.Addr().String()
}

var noRedirect = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func login(base, name, room string) (*http.Cookie, *http.Response, error) {
	res, err := noRedirect.PostForm(base+"/login", url.Values{"username": {name}, "roomid": {room}})
	if err != nil {
		return nil, nil, err
	}
	res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == sessionCookie {
			return c, res, nil
		}
	}
	return nil, res, fmt.Errorf("no session cookie, status %d", res.StatusCode)
}

func mustLogin(t *testing.T, base, name string) *http.Cookie {
	t.Helper()
	c, _, err := login(base, name, "room")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func dial(base, room, token string) (*websocket.Conn, error) {
	ws, res, err := websocket.DefaultDialer.Dial(
		"ws"+strings.TrimPrefix(base, "http")+"/ws/"+url.PathEscape(room),
		http.Header{"Cookie": {sessionCookie + "=" + token}})
	if err != nil && res != nil {
		err = fmt.Errorf("%w: status %d", err, res.StatusCode)
	}
	return ws, err
}

func mustDial(t *testing.T, base, room, token string) *websocket.Conn {
	t.Helper()
	ws, err := dial(base, room, token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	return ws
}

// next reads until a message of the wanted type arrives.
func next(ws *websocket.Conn, kind types.MessageType) (types.Message, error) {
	ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	for {
		var m types.Message
		if err := ws.ReadJSON(&m); err != nil {
			return m, err
		}
		if m.Type == kind {
			return m, nil
		}
	}
}

func get(t *testing.T, url, token string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if token != "" {
		req.Header.Set("Cookie", sessionCookie+"="+token)
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

// parallel runs f n times at once and reports every error.
func parallel(t *testing.T, n int, f func(i int) error) {
	t.Helper()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f(i); err != nil {
				t.Errorf("#%d: %v", i, err)
			}
		}()
	}
	wg.Wait()
}

func TestUsersAndRoomsStaySeparate(t *testing.T) {
	t.Parallel()
	base := start(t, Options{})
	const n = 60
	var ready sync.WaitGroup
	ready.Add(n)
	parallel(t, n, func(i int) error {
		user, room := fmt.Sprintf("user-%03d", i), fmt.Sprintf("room-%03d", i)
		joined := false
		defer func() {
			if !joined {
				ready.Done()
			}
		}()
		cookie, _, err := login(base, user, room)
		if err != nil {
			return err
		}
		ws, err := dial(base, room, cookie.Value)
		if err != nil {
			return err
		}
		defer ws.Close()
		if m, err := next(ws, types.MessageTypeJoined); err != nil || m.UserName != user || m.RoomID != room {
			return fmt.Errorf("join: got %+v, %v", m, err)
		}
		joined = true
		ready.Done()
		ready.Wait()
		for j := 0; j < 20; j++ {
			text := fmt.Sprintf("%s %d", user, j)
			if err := ws.WriteJSON(types.Message{Type: types.MessageTypeTextMessage, Message: text}); err != nil {
				return err
			}
			m, err := next(ws, types.MessageTypeTextMessage)
			if err != nil || m.UserName != user || m.RoomID != room || m.Message != text {
				return fmt.Errorf("wanted %q, got %+v, %v", text, m, err)
			}
			req, _ := http.NewRequest("GET", base+"/chat/"+room, nil)
			req.AddCookie(cookie)
			res, err := noRedirect.Do(req)
			if err != nil {
				return err
			}
			page, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if !strings.Contains(string(page), `"`+user+`"`) || !strings.Contains(string(page), `"`+room+`"`) {
				return fmt.Errorf("chat page is for someone else")
			}
		}
		return nil
	})
}

func TestLoginTokenStaysSecret(t *testing.T) {
	t.Parallel()
	base := start(t, Options{})
	alice, bob := mustLogin(t, base, "alice"), mustLogin(t, base, "bob")
	if !alice.HttpOnly || alice.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie is not protected: %v", alice)
	}

	bobWs := mustDial(t, base, "room", bob.Value)
	aliceWs := mustDial(t, base, "room", alice.Value)
	// The sender can't choose who a message comes from, or fake a notice.
	aliceWs.WriteJSON(types.Message{Type: types.MessageTypeLeft, Message: "fake"})
	aliceWs.WriteJSON(types.Message{Type: types.MessageTypeTextMessage, Message: "<b>hi</b>", UserID: "x", UserName: "bob", RoomID: "other"})
	var publicID string
	for publicID == "" {
		bobWs.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, data, err := bobWs.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), alice.Value) || strings.Contains(string(data), "fake") {
			t.Fatalf("leaked or faked: %s", data)
		}
		if strings.Contains(string(data), "TEXT_MESSAGE") {
			if !strings.Contains(string(data), `"username":"alice"`) || !strings.Contains(string(data), "&lt;b&gt;hi") {
				t.Fatalf("wrong sender or unescaped: %s", data)
			}
			publicID = regexp.MustCompile(`"user_id":"([^"]+)"`).FindStringSubmatch(string(data))[1]
		}
	}

	if _, page := get(t, base+"/chat/room", alice.Value); strings.Contains(page, alice.Value) || !strings.Contains(page, publicID) {
		t.Error("the page must show the public id and not the token")
	}
	payload, signature, _ := strings.Cut(alice.Value, ".")
	_, bobSignature, _ := strings.Cut(bob.Value, ".")
	for _, token := range []string{"", publicID, payload, payload + ".", payload + "." + bobSignature, "." + signature} {
		if res, _ := get(t, base+"/chat/room", token); res.StatusCode != http.StatusFound {
			t.Errorf("token %q was accepted", token)
		}
		if ws, err := dial(base, "room", token); err == nil {
			ws.Close()
			t.Errorf("token %q opened a socket", token)
		}
	}
}

func TestSimultaneousLogins(t *testing.T) {
	t.Parallel()
	base := start(t, Options{})
	var tokens sync.Map
	parallel(t, 100, func(i int) error {
		c, _, err := login(base, fmt.Sprint("user", i), "room")
		if err != nil {
			return err
		}
		if _, dup := tokens.LoadOrStore(c.Value, i); dup {
			return fmt.Errorf("token was given out twice")
		}
		return nil
	})
}

// Everyone pings and chats at once, so each connection gets pongs and
// broadcasts at the same time. Nothing may be lost.
func TestBusyRoom(t *testing.T) {
	t.Parallel()
	base := start(t, Options{})
	const n, each = 20, 50
	conns := make([]*websocket.Conn, n)
	for i := range conns {
		conns[i] = mustDial(t, base, "room", mustLogin(t, base, fmt.Sprint("user", i)).Value)
		// The server adds a client to the room just after the connection opens.
		if _, err := next(conns[i], types.MessageTypeJoined); err != nil {
			t.Fatal(err)
		}
	}
	parallel(t, n, func(i int) error {
		ws := conns[i]
		go func() {
			for j := 0; j < each; j++ {
				ws.WriteJSON(types.Message{Type: types.MessageTypePing})
				ws.WriteJSON(types.Message{Type: types.MessageTypeTextMessage, Message: fmt.Sprint(j)})
			}
		}()
		pongs, texts := 0, 0
		for pongs < each || texts < n*each {
			var m types.Message
			ws.SetReadDeadline(time.Now().Add(15 * time.Second))
			if err := ws.ReadJSON(&m); err != nil {
				return fmt.Errorf("after %d pongs and %d messages: %w", pongs, texts, err)
			}
			switch m.Type {
			case types.MessageTypePong:
				pongs++
			case types.MessageTypeTextMessage:
				texts++
			}
		}
		return nil
	})
}

func TestMessageSizeLimit(t *testing.T) {
	t.Parallel()
	base := start(t, Options{})
	sender := mustDial(t, base, "room", mustLogin(t, base, "sender").Value)
	other := mustDial(t, base, "room", mustLogin(t, base, "other").Value)

	text := strings.Repeat("x", socket.MaxMessageBytes-200)
	sender.WriteJSON(types.Message{Type: types.MessageTypeTextMessage, Message: text})
	if m, err := next(other, types.MessageTypeTextMessage); err != nil || m.Message != text {
		t.Fatalf("a message under the limit was lost: %v", err)
	}

	if _, err := next(sender, types.MessageTypeTextMessage); err != nil {
		t.Fatal(err)
	}

	sender.WriteMessage(websocket.TextMessage, make([]byte, 4<<20))
	if _, err := next(sender, types.MessageTypeTextMessage); err == nil {
		t.Fatal("sender of a huge message is still connected")
	}
	if _, err := next(other, types.MessageTypeLeft); err != nil {
		t.Fatalf("the rest of the room was affected: %v", err)
	}

	js, err := os.ReadFile("static/index.js")
	if err != nil || !strings.Contains(string(js), fmt.Sprintf("maxMessageBytes = %d * 1024;", socket.MaxMessageBytes/1024)) {
		t.Error("static/index.js has a different message limit")
	}
}

func TestConnectionLimits(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		limits   socket.Limits
		sameUser bool
		reason   string
	}{
		"total":    {socket.Limits{Total: 3}, false, socket.ErrServerFull.Error()},
		"per user": {socket.Limits{PerUser: 3}, true, socket.ErrTooManyUser.Error()},
		"per ip":   {socket.Limits{PerIP: 3}, false, socket.ErrTooManyIP.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			base := start(t, Options{Limits: tc.limits})
			shared := mustLogin(t, base, "user").Value
			connect := func() *websocket.Conn {
				token := shared
				if !tc.sameUser {
					token = mustLogin(t, base, "user").Value
				}
				return mustDial(t, base, "room", token)
			}
			var open []*websocket.Conn
			for i := 0; i < 3; i++ {
				ws := connect()
				if _, err := next(ws, types.MessageTypeJoined); err != nil {
					t.Fatal(err)
				}
				open = append(open, ws)
			}

			began := time.Now()
			_, err := next(connect(), types.MessageTypeJoined)
			if e, ok := err.(*websocket.CloseError); !ok || e.Code != websocket.CloseTryAgainLater || e.Text != tc.reason {
				t.Fatalf("got %v, wanted a close saying %q", err, tc.reason)
			}
			if d := time.Since(began); d > 2*time.Second {
				t.Errorf("refusal took %v", d)
			}

			open[0].Close()
			if _, err := next(open[1], types.MessageTypeLeft); err != nil {
				t.Fatal(err)
			}
			if _, err := next(connect(), types.MessageTypeJoined); err != nil {
				t.Errorf("the freed slot was not reused: %v", err)
			}
		})
	}
}

func TestSessionsSurviveRestartWithSecret(t *testing.T) {
	t.Parallel()
	secret := strings.Repeat("s", 32)
	cookie := mustLogin(t, start(t, Options{SessionSecret: secret}), "alice")
	if res, _ := get(t, start(t, Options{SessionSecret: secret})+"/chat/room", cookie.Value); res.StatusCode != 200 {
		t.Error("login was lost")
	}
	if res, _ := get(t, start(t, Options{})+"/chat/room", cookie.Value); res.StatusCode == 200 {
		t.Error("login was accepted with another secret")
	}
	if _, err := NewApp(Options{SessionSecret: "short"}); err == nil {
		t.Error("a short secret was accepted")
	}
}

// Everything must work behind a proxy that strips a path prefix.
func TestPathPrefix(t *testing.T) {
	t.Parallel()
	for name, known := range map[string]string{"known": "/emsg", "unknown": ""} {
		t.Run(name, func(t *testing.T) { testPathPrefix(t, known) })
	}
}

func testPathPrefix(t *testing.T, known string) {
	target, _ := url.Parse(start(t, Options{BasePath: known}))
	front := httptest.NewServer(http.StripPrefix("/emsg", httputil.NewSingleHostReverseProxy(target)))
	defer front.Close()
	base := front.URL + "/emsg"

	for _, room := range []string{"room", "اتاق ۱", "a b/c?d#e%"} {
		cookie, res, err := login(base, "alice", room)
		if err != nil {
			t.Fatal(err)
		}
		if cookie.Path != "/"+strings.Trim(known, "/") {
			t.Errorf("cookie path is %q", cookie.Path)
		}
		chatURL, err := res.Location()
		if err != nil || !strings.HasPrefix(chatURL.Path, "/emsg/chat/") {
			t.Fatalf("redirected to %v, %v", chatURL, err)
		}
		loggedOut, _ := get(t, chatURL.String(), "")
		if home, err := loggedOut.Location(); err != nil || home.Path != "/emsg/" || home.Query().Get("rid") != room {
			t.Errorf("logged out: redirected to %v, %v", home, err)
		}
		pages := []string{base + "/", chatURL.String(), chatURL.String() + "/"}
		if known != "" {
			pages = append(pages, base)
		}
		for _, page := range pages {
			res, body := get(t, page, cookie.Value)
			if res.StatusCode != 200 {
				t.Fatalf("%s: status %d", page, res.StatusCode)
			}
			links := regexp.MustCompile(`(?:src|href|action)="([^"]*)"`).FindAllStringSubmatch(body, -1)
			if len(links) < 1 {
				t.Fatalf("%s: found no links", page)
			}
			for _, link := range links {
				if strings.HasSuffix(link[1], "login") {
					continue
				}
				from, _ := url.Parse(page)
				to, _ := from.Parse(link[1])
				if res, _ := get(t, to.String(), ""); res.StatusCode != 200 {
					t.Errorf("%s: %s gives %d", page, link[1], res.StatusCode)
				}
			}
		}
		ws := mustDial(t, base, room, cookie.Value)
		if m, err := next(ws, types.MessageTypeJoined); err != nil || m.RoomID != room {
			t.Errorf("joined %q, wanted %q (%v)", m.RoomID, room, err)
		}
	}
}

func TestStaticFilesAreCompressed(t *testing.T) {
	t.Parallel()
	base := start(t, Options{})
	want, err := os.ReadFile("static/tailwind4.1.10.global.js")
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(headers map[string]string) (*http.Response, []byte) {
		req, _ := http.NewRequest("GET", base+"/static/tailwind4.1.10.global.js", nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := (&http.Transport{DisableCompression: true}).RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res, body
	}

	if _, body := fetch(nil); string(body) != string(want) {
		t.Error("a client without gzip got something else")
	}
	res, body := fetch(map[string]string{"Accept-Encoding": "gzip, deflate"})
	r, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil || len(body) > len(want)/3 || !strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("not compressed: %d bytes, %v, %v", len(body), res.Header, err)
	}
	if plain, _ := io.ReadAll(r); string(plain) != string(want) {
		t.Error("the compressed file is different")
	}
	res, body = fetch(map[string]string{"Accept-Encoding": "gzip", "If-None-Match": res.Header.Get("ETag")})
	if res.StatusCode != http.StatusNotModified || len(body) > 0 {
		t.Errorf("sent an unchanged file again: status %d", res.StatusCode)
	}
}

func TestBadInput(t *testing.T) {
	t.Parallel()
	base := start(t, Options{})
	for _, form := range []url.Values{
		{"username": {"a"}, "roomid": {".."}},
		{"username": {"a"}, "roomid": {strings.Repeat("r", maxRoomLength+1)}},
		{"username": {strings.Repeat("u", maxNameLength+1)}},
	} {
		res, err := noRedirect.PostForm(base+"/login", form)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest || len(res.Cookies()) > 0 {
			t.Errorf("%.40v: status %d", form, res.StatusCode)
		}
	}
	if res, _ := get(t, base+"/healthz", ""); res.StatusCode != 200 {
		t.Errorf("/healthz gives %d", res.StatusCode)
	}
}

// The app is for when there is no internet.
func TestPagesLoadNothingExternal(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"templates/index.gohtml", "templates/chat.gohtml", "static/index.js"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "http://www.w3.org/2000/svg", "")
		if m := regexp.MustCompile(`(https?:)?//[a-z0-9-]+\.[a-z]`).FindString(text); m != "" {
			t.Errorf("%s refers to %s", file, m)
		}
	}
}
