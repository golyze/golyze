package options

import (
	"context"
	"io"
	"os"
	"time"
)

type OtherReader struct{}

// OptionsOther is not the only list.
type OptionsOther struct{}

// Is another form.
type OtherListed struct{}

// Has another form.
func OtherFormed() {}

func (OtherReader) Read2() {}

var OtherVariable = 1

const OtherConstant = 1

func OtherErrors(w io.StringWriter, c io.Closer, f *os.File) {
	f.Close()
	c.Close()
	w.WriteString("x")
	f.Sync()
	os.Remove("x")
	os.RemoveAll("x")
	os.Chdir("x")
	otherLocal()
}

func otherLocal() error { return nil }

func OtherForbidden() (string, time.Time) {
	println("x")
	now := time.Now()
	return os.Getenv("X"), now
}

func OtherParameters(
	ctx context.Context,
	req int,
	res int,
) {
}

func OtherStrings() []string {
	return []string{
		"pin", "pin", "pin",
		"cloth", "cloth", "cloth",
	}
}

// OtherWords is about a langauge
// or a Langauge
// that is recieved.
func OtherWords() {
	// Or the the one.

	// And and one more.
	// It it goes on.
}
