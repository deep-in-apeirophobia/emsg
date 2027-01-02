package routers

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	"github.com/gofiber/fiber/v2"
)

type gzipped struct {
	data []byte
	etag string
}

// serveStatic serves the files in dir, gzipped for browsers that accept it. The
// encryption module is several megabytes, and emsg has to work on slow lines.
// It compresses once, at startup, to save CPU and memory later.
func serveStatic(app *fiber.App, prefix, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	files := make(map[string]gzipped)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		w.Write(data)
		if err := w.Close(); err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		files[entry.Name()] = gzipped{bytes.Clone(buf.Bytes()), `"` + hex.EncodeToString(sum[:16]) + `"`}
	}

	app.Get(prefix+"/:file", func(c *fiber.Ctx) error {
		// The encryption module and its loader must come from the same release,
		// so browsers have to ask each time. Unchanged files aren't sent again.
		c.Set(fiber.HeaderCacheControl, "no-cache")
		c.Vary(fiber.HeaderAcceptEncoding)
		file, ok := files[c.Params("file")]
		// Fiber reads a missing header as "anything", but that client may not unpack gzip.
		if !ok || c.Get(fiber.HeaderAcceptEncoding) == "" || c.AcceptsEncodings("gzip") != "gzip" {
			return c.Next()
		}
		c.Set(fiber.HeaderETag, file.etag)
		if c.Get(fiber.HeaderIfNoneMatch) == file.etag {
			return c.SendStatus(fiber.StatusNotModified)
		}
		c.Type(filepath.Ext(c.Params("file")))
		c.Set(fiber.HeaderContentEncoding, "gzip")
		return c.Send(file.data)
	})
	app.Static(prefix, dir)
	return nil
}
