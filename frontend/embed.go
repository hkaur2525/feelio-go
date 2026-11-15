// Package frontend embeds the statically exported Next.js app (frontend/out).
//
// go:embed cannot reference parent directories, so this file lives next to the
// `out` directory it embeds. Run `npm run build` in this directory before
// `go build`; out/.gitkeep keeps the build working before the first export.
package frontend

import (
	"embed"
	"io/fs"
)

//go:embed all:out
var embedded embed.FS

// ProfileQuestions is lib/profile-questions.json: the single source of truth for
// the family-member profile form (frontend) and for server-side validation and
// the AI prompt builder (backend).
//
//go:embed lib/profile-questions.json
var ProfileQuestions []byte

// Dist returns the exported site rooted at out/.
func Dist() fs.FS {
	sub, err := fs.Sub(embedded, "out")
	if err != nil {
		panic(err) // out/ is guaranteed to exist by the embed directive
	}
	return sub
}
