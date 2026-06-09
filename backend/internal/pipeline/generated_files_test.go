package pipeline

import "testing"

func TestParseGeneratedFileBlocksEnvelope(t *testing.T) {
	input := `<<<FILE: backend/controllers/articles.js>>>
const x = 1;
<<<ENDFILE>>>`

	files := parseGeneratedFileBlocks(input)
	if got := files["backend/controllers/articles.js"]; got != "const x = 1;" {
		t.Fatalf("unexpected parsed content: %q", got)
	}
}

func TestParseGeneratedFileBlocksLooseFormat(t *testing.T) {
	input := `-backend/controllers/articles.js const { Article } = require("../models");
module.exports = {};
<<<ENDFILE

backend/migrations/20240101000000-add-viewCount-to-article.js
"use strict";
module.exports = {};
<<<ENDFILE`

	files := parseGeneratedFileBlocks(input)
	if len(files) != 2 {
		t.Fatalf("expected 2 files, got %d: %#v", len(files), files)
	}
	if got := files["backend/controllers/articles.js"]; got != `const { Article } = require("../models");
module.exports = {};` {
		t.Fatalf("unexpected controller content: %q", got)
	}
	if got := files["backend/migrations/20240101000000-add-viewCount-to-article.js"]; got != `"use strict";
module.exports = {};` {
		t.Fatalf("unexpected migration content: %q", got)
	}
}

func TestParseGeneratedFileBlocksIgnoresProseListItems(t *testing.T) {
	// Markdown prose listing files WITHOUT any <<<ENDFILE marker must not be
	// parsed as generated files. Regression guard: an optional terminator made
	// the non-greedy content collapse to "" here, producing spurious empty files.
	prose := "Here is the plan:\n- backend/server.js main entry server\n- backend/routes.js the routes\nSee above."
	if files := parseGeneratedFileBlocks(prose); len(files) != 0 {
		t.Fatalf("expected no files from prose, got %#v", files)
	}
}

func TestParseGeneratedFileBlocksDoesNotReparseEnvelopeContentPathLines(t *testing.T) {
	input := `<<<FILE: frontend/src/App.jsx>>>
const files = [
  "backend/migrations/001-init.js",
];
frontend/src/NotAFile.jsx
export default App;
<<<ENDFILE>>>`

	files := parseGeneratedFileBlocks(input)
	if len(files) != 1 {
		t.Fatalf("expected only the envelope file, got %#v", files)
	}
	if _, ok := files["frontend/src/NotAFile.jsx"]; ok {
		t.Fatalf("content path line was parsed as a generated file: %#v", files)
	}
}

func TestNormalizeGeneratedPathRejectsContentPollutedPath(t *testing.T) {
	badPath := "backend/controllers/articles.js\nconst { Article } = require(\"../models\");"
	if got, ok := NormalizeGeneratedPath(badPath); ok {
		t.Fatalf("expected polluted path to be rejected, got %q", got)
	}
}

func TestNormalizeGeneratedPathPreservesDotDirectory(t *testing.T) {
	// Leading-dot directories/files (e.g. the knowledge stage's
	// ".super-individual/knowledge-*.md", or dotfiles like ".gitignore") must
	// not have their dot stripped. Regression guard: a '.' in the trim cutset
	// turned ".super-individual/knowledge-x.md" into "super-individual/...",
	// which broke file sync and aborted the pipeline.
	for _, in := range []string{".gitignore", ".super-individual/knowledge-2026-01-02T03-04-05.md", ".env"} {
		got, ok := NormalizeGeneratedPath(in)
		if !ok {
			t.Fatalf("expected %q to be valid, got rejected", in)
		}
		if got != in {
			t.Fatalf("dot path mangled: input %q -> %q", in, got)
		}
	}
}

func TestSanitizeGeneratedFileMapDropsInvalidPaths(t *testing.T) {
	files := sanitizeGeneratedFileMap(map[string]string{
		"backend/controllers/articles.js\nconst x = 1;": "bad",
		"backend/controllers/articles.js":               "good",
		"../escape.js":                                  "escape",
	})

	if len(files) != 1 {
		t.Fatalf("expected one valid file, got %#v", files)
	}
	if got := files["backend/controllers/articles.js"]; got != "good" {
		t.Fatalf("unexpected valid content: %q", got)
	}
}
