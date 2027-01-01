package main

import (
	"log"
	"os"
	"path/filepath"
	"strconv"

	"msg.atrin.dev/mskas/handlers/socket"
	"msg.atrin.dev/mskas/helpers"
	"msg.atrin.dev/mskas/routers"
)

// Set by the release build.
var (
	Version = "dev"
	Commit  = "unknown"
	Date    = "unknown"
)

func envInt(name string, fallback int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		log.Fatalf("%s must be a number, 0 for no limit", name)
	}
	return n
}

// findAssets lets the binary be started from any directory: if templates/
// isn't here, use the directory the binary is in.
func findAssets() {
	if _, err := os.Stat("templates"); err == nil {
		return
	}
	if exe, err := os.Executable(); err == nil {
		os.Chdir(filepath.Dir(exe))
	}
}

func main() {
	log.Printf("emsgkas %s (%s, %s)", Version, Commit, Date)
	findAssets()

	app, err := routers.NewApp(routers.Options{
		Limits: socket.Limits{
			Total:   envInt("MAX_CONNECTIONS", 500),
			PerUser: envInt("MAX_CONNECTIONS_PER_USER", 5),
			PerIP:   envInt("MAX_CONNECTIONS_PER_IP", 100),
		},
		SessionSecret: os.Getenv("SESSION_SECRET"),
		BasePath:      os.Getenv("BASE_PATH"),
	})
	if err != nil {
		log.Fatalln("Failed to start, are templates/ and static/ next to the binary?", err)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "4000"
	}

	cert, err := helpers.GetCertificate()
	if err != nil || cert == nil {
		log.Println("No certificate, using plain http", err)
		err = app.Listen(":" + port)
	} else {
		err = app.ListenTLSWithCertificate(":"+port, *cert)
	}
	if err != nil {
		log.Fatalln(err)
	}
}
