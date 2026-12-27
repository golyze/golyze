package lsp

import (
	"encoding/json"
	"net/url"
	"path/filepath"
)

// The parts of the Language Server Protocol that golyze uses.

type initializeParams struct {
	Capabilities struct {
		General struct {
			PositionEncodings []string `json:"positionEncodings"`
		} `json:"general"`
		Workspace struct {
			DidChangeWatchedFiles struct {
				DynamicRegistration    bool `json:"dynamicRegistration"`
				RelativePatternSupport bool `json:"relativePatternSupport"`
			} `json:"didChangeWatchedFiles"`
		} `json:"workspace"`
		TextDocument struct {
			CodeAction struct {
				CodeActionLiteralSupport *struct{} `json:"codeActionLiteralSupport"`
				DataSupport              bool      `json:"dataSupport"`
				ResolveSupport           struct {
					Properties []string `json:"properties"`
				} `json:"resolveSupport"`
			} `json:"codeAction"`
		} `json:"textDocument"`
	} `json:"capabilities"`
	InitializationOptions json.RawMessage `json:"initializationOptions"`
	RootURI               string          `json:"rootUri"`
	WorkspaceFolders      []struct {
		URI string `json:"uri"`
	} `json:"workspaceFolders"`
}

// foldersOf returns the folders of the workspace, without symbolic links.
func foldersOf(p initializeParams) []string {
	uris := []string{p.RootURI}
	for _, f := range p.WorkspaceFolders {
		uris = append(uris, f.URI)
	}
	var out []string
	for _, uri := range uris {
		if path := pathOf(uri); path != "" {
			out = append(out, resolved(path))
		}
	}
	return out
}

// documentParams are those of every notification about a document. Each has a
// part of them.
type documentParams struct {
	TextDocument struct {
		URI     string `json:"uri"`
		Version *int   `json:"version"`
		Text    string `json:"text"`
	} `json:"textDocument"`
	ContentChanges []struct {
		Text string `json:"text"`
	} `json:"contentChanges"`
}

type watchedFilesParams struct {
	Changes []struct {
		URI string `json:"uri"`
	} `json:"changes"`
}

type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type textRange struct {
	Start position `json:"start"`
	End   position `json:"end"`
}

func (p position) before(q position) bool {
	return p.Line < q.Line || p.Line == q.Line && p.Character < q.Character
}

type diagnostic struct {
	Range    textRange `json:"range"`
	Severity int       `json:"severity"`
	Code     string    `json:"code"`
	Source   string    `json:"source"`
	Message  string    `json:"message"`

	// offer is the finding when golyze offers its fix. The client gets none of it.
	offer Finding
}

type codeActionParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Range   textRange `json:"range"`
	Context struct {
		Diagnostics []namedDiagnostic `json:"diagnostics"`
		Only        []string          `json:"only"`
	} `json:"context"`
}

// namedDiagnostic is one that a client has, also of another server, whose code
// can be a number and whose message an object.
type namedDiagnostic struct {
	Range   textRange `json:"range"`
	Code    any       `json:"code"`
	Message any       `json:"message"`
}

type codeAction struct {
	Title       string         `json:"title"`
	Kind        string         `json:"kind"`
	Diagnostics []diagnostic   `json:"diagnostics,omitempty"`
	IsPreferred bool           `json:"isPreferred,omitempty"`
	Edit        *workspaceEdit `json:"edit,omitempty"`
	Data        *Finding       `json:"data,omitempty"`
}

type workspaceEdit struct {
	DocumentChanges []documentEdit `json:"documentChanges"`
}

type documentEdit struct {
	TextDocument struct {
		URI string `json:"uri"`
		// Version is null for a file that is not open.
		Version *int `json:"version"`
	} `json:"textDocument"`
	Edits []textEdit `json:"edits"`
}

type textEdit struct {
	Range   textRange `json:"range"`
	NewText string    `json:"newText"`
}

// Severities of a diagnostic, and types of a message to the user or the log.
const (
	severityError   = 1
	severityWarning = 2
	severityInfo    = 3
)

const (
	utf8Encoding  = "utf-8"
	utf16Encoding = "utf-16"
)

// syncFull has the client send the whole text of a document with each change.
const syncFull = 1

// pathOf returns the file that a URI names, or "" when it names none, such as a
// document that was never saved.
func pathOf(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Host != "" && u.Host != "localhost" || !filepath.IsAbs(u.Path) {
		return ""
	}
	return filepath.Clean(u.Path)
}

func uriOf(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }
