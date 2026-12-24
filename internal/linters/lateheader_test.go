package linters

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

const lateHeaderCases = `package a

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"text/template"
)

func newNonce(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Header().Set("Cache-Control", "no-store") // want "WriteHeader sends the headers before this, so net/http ignores this change of Cache-Control"
}

func changes(w http.ResponseWriter, c *http.Cookie, key string) {
	w.Header().Set("A", "a")
	http.SetCookie(w, c)
	w.Write(nil)
	w.Header().Add("A", "a")     // want "Write sends the headers"
	w.Header().Del("A")          // want "this change of A"
	w.Header()["A"] = nil        // want "this change of A"
	w.Header().Set(key, "a")     // want "this change of the headers"
	http.SetCookie(w, c)         // want "this cookie"
	_ = w.Header().Get("A")
}

func alias(w http.ResponseWriter) {
	h := w.Header()
	h.Set("A", "a")
	w.WriteHeader(500)
	h.Set("A", "a") // want "WriteHeader"
	h["A"] = nil    // want "WriteHeader"
}

func errorf(w http.ResponseWriter) {
	http.Error(w, "no", 500)
	w.Header().Set("A", "a") // want "http.Error sends"
}

func missingReturn(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		http.Redirect(w, r, "/", http.StatusFound)
	}
	w.Header().Set("A", "a") // want "http.Redirect sends"
}

func returned(w http.ResponseWriter, err error) {
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("A", "a")
}

func ended(w http.ResponseWriter, err error) {
	if err != nil {
		w.WriteHeader(500)
		log.Fatal(err)
	}
	if err != nil {
		w.WriteHeader(500)
		panic(err)
	}
	w.Header().Set("A", "a")
}

func informational(w http.ResponseWriter) {
	w.WriteHeader(http.StatusEarlyHints)
	w.Header().Set("A", "a")
	w.WriteHeader(http.StatusSwitchingProtocols)
	w.Header().Set("A", "a") // want "WriteHeader"
}

func kept(w http.ResponseWriter, b []byte) {
	n, err := w.Write(b)
	if n == 0 && err != nil {
		w.Header().Set("A", "a")
	}
}

func keptCopy(w http.ResponseWriter, r io.Reader) (int64, error) {
	n, err := io.Copy(w, r)
	w.Header().Set("A", "a")
	return n, err
}

func discarded(w http.ResponseWriter, b []byte) {
	_, _ = w.Write(b)
	w.Header().Set("A", "a") // want "Write"
}

func printed(w http.ResponseWriter) {
	fmt.Fprintln(w, "x")
	w.Header().Set("A", "a") // want "fmt.Fprintln"
}

func stringed(w http.ResponseWriter) {
	io.WriteString(w, "x")
	w.Header().Set("A", "a") // want "io.WriteString"
}

func flushed(w http.ResponseWriter) {
	f, ok := w.(http.Flusher)
	if !ok {
		return
	}
	f.Flush()
	w.Header().Set("A", "a") // want "Flush"
}

func controller(w http.ResponseWriter) {
	http.NewResponseController(w).Flush()
	w.Header().Set("A", "a") // want "Flush"
}

func encoded(w http.ResponseWriter, v any) {
	if err := json.NewEncoder(w).Encode(v); err != nil {
		w.Header().Set("A", "a")
		return
	}
	w.Header().Set("A", "a") // want "Encode"
}

func encodedLater(w http.ResponseWriter, v any) {
	enc := json.NewEncoder(w)
	err := enc.Encode(v)
	if err != nil {
		w.Header().Set("A", "a")
		return
	}
	w.Header().Set("A", "a") // want "Encode"
}

func encodedInline(w http.ResponseWriter, v any) {
	if json.NewEncoder(w).Encode(v) != nil {
		w.Header().Set("A", "a")
	}
}

func executed(w http.ResponseWriter, t *template.Template, r io.Reader) {
	if err := t.Execute(w, nil); err != nil {
		w.Header().Set("A", "a")
		return
	}
	w.Header().Set("A", "a") // want "Execute"
}

func copied(w http.ResponseWriter, r io.Reader) {
	if _, err := io.Copy(w, r); err != nil {
		w.Header().Set("A", "a")
		return
	}
}

func errorAgain(w http.ResponseWriter, v any) {
	err := json.NewEncoder(w).Encode(v)
	err = fmt.Errorf("x: %w", err)
	if err != nil {
		w.Header().Set("A", "a") // want "Encode"
	}
}

func conditions(w http.ResponseWriter, v any, more bool) {
	if err := json.NewEncoder(w).Encode(v); err != nil && !errors.Is(err, io.EOF) {
		w.Header().Set("A", "a")
		return
	}
}

func reversed(w http.ResponseWriter, v any) {
	var err = json.NewEncoder(w).Encode(v)
	if nil != err {
		w.Header().Set("A", "a")
		return
	}
	if !(err == nil) {
		w.Header().Set("A", "a")
	}
	w.Header().Set("A", "a") // want "Encode"
}

func taglessSwitch(w http.ResponseWriter, v any) {
	err := json.NewEncoder(w).Encode(v)
	switch {
	default:
		w.Header().Set("A", "a") // want "Encode"
	case err != nil:
		w.Header().Set("A", "a")
	}
}

func errorTests(w http.ResponseWriter, v any) {
	err := json.NewEncoder(w).Encode(v)
	var unsupported *json.UnsupportedTypeError
	if errors.As(err, &unsupported) {
		w.Header().Set("A", "a")
		return
	}
	if errors.Is(err, io.EOF) || err == io.ErrUnexpectedEOF {
		w.Header().Set("A", "a")
		return
	}
	switch err {
	case nil:
		w.Header().Set("A", "a") // want "Encode"
	case io.EOF:
		w.Header().Set("A", "a")
	default:
		w.Header().Set("A", "a")
	}
	switch err.(type) {
	case nil:
		w.Header().Set("A", "a") // want "Encode"
	default:
		w.Header().Set("A", "a")
	}
	if err != io.EOF {
		w.Header().Set("A", "a") // want "Encode"
	}
}

func failedFlush(w http.ResponseWriter) {
	if err := http.NewResponseController(w).Flush(); err != nil {
		w.Header().Set("A", "a")
		return
	}
	w.Header().Set("A", "a") // want "Flush"
}

func literalPrefix(w http.ResponseWriter, k string) {
	w.WriteHeader(200)
	w.Header().Set("Trailer:"+k, "a")
	w.Header().Set("X-"+k, "a") // want "this change of the headers"
}

func declareSum(w http.ResponseWriter) { w.Header().Set("Trailer", "X-Sum") }

func declaredByHelper(w http.ResponseWriter) {
	declareSum(w)
	w.WriteHeader(200)
	w.Header().Set("X-Sum", "a")
}

func sentinelFirst(w http.ResponseWriter, v any) {
	err := json.NewEncoder(w).Encode(v)
	if io.EOF == err {
		w.Header().Set("A", "a")
	}
}

func declareMap(h http.Header) { h.Set("Trailer", "X-Map") }

func declaredOnMap(w http.ResponseWriter) {
	declareMap(w.Header())
	w.WriteHeader(200)
	w.Header().Set("X-Map", "a")
}

func trailers(w http.ResponseWriter) {
	w.Header().Set("Trailer", "X-A, x-b")
	w.Header().Add("Trailer", "X-C")
	w.WriteHeader(200)
	w.Header().Set("X-A", "a")
	w.Header().Set("X-B", "b")
	w.Header()["X-C"] = nil
	w.Header().Set(http.TrailerPrefix+"X-D", "d")
	w.Header().Set("X-E", "e") // want "X-E"
}

func trailerMap(w http.ResponseWriter, names []string) {
	w.Header()["Trailer"] = []string{"X-A"}
	w.WriteHeader(200)
	w.Header().Set("X-A", "a")
	w.Header().Set("X-F", "b") // want "X-F"
}

func unknownTrailer(w http.ResponseWriter, name string) {
	w.Header().Set("Trailer", name)
	w.WriteHeader(200)
	w.Header().Set("X-A", "a")
}

func prefixed(w http.ResponseWriter, key string) {
	w.WriteHeader(200)
	k := http.TrailerPrefix + key
	w.Header().Set(k, "a")
}

func flagged(w http.ResponseWriter, ch chan []byte) {
	sent := false
	for b := range ch {
		if !sent {
			w.Header().Set("A", "a")
			sent = true
		}
		w.Write(b)
	}
	w.Header().Set("A", "a") // want "Write"
}

func forever(w http.ResponseWriter, ch chan []byte) {
	for {
		b, ok := <-ch
		if !ok {
			break
		}
		w.Write(b)
	}
	w.Header().Set("A", "a") // want "Write"
}

func switched(w http.ResponseWriter, n int) {
	switch n {
	case 0:
		w.WriteHeader(200)
		fallthrough
	case 1:
		w.Header().Set("A", "a") // want "WriteHeader"
	case 2:
		w.Header().Set("A", "a")
	}
}

func deferred(w http.ResponseWriter) {
	defer w.WriteHeader(200)
	go w.Write(nil)
	w.Header().Set("A", "a")
	func() {
		w.WriteHeader(200)
		w.Header().Set("A", "a") // want "WriteHeader"
	}()
	w.Header().Set("A", "a")
}

func replaced(w http.ResponseWriter, other func() http.ResponseWriter) {
	w.WriteHeader(200)
	w = other()
	w.Header().Set("A", "a")
}

type recorder struct{ http.ResponseWriter }

func notAParameter(r recorder) {
	var w http.ResponseWriter = r
	w.WriteHeader(200)
	w.Header().Set("A", "a")
}
`

const lateHeaderTestCases = `package a

import "net/http"

func helper(w http.ResponseWriter) {
	w.WriteHeader(200)
	w.Header().Set("A", "a")
}
`

func TestLateHeader(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{"a/a.go": lateHeaderCases, "a/a_test.go": lateHeaderTestCases})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	analysistest.Run(t, dir, lateHeaderCheck().Analyzer, "a")
}
