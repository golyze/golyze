package pkg

import (
	"bytes"
	"fmt"
)

func variadic(buf *bytes.Buffer, format string, args ...interface{}) {
	buf.WriteString(fmt.Sprintf(format, args...))       //@ diag(`Use fmt.Fprintf`)
	buf.WriteString((fmt.Sprint(args...)))              //@ diag(`Use fmt.Fprint`)
	buf.Write([]byte(fmt.Sprintln(args...)))            //@ diag(`Use fmt.Fprintln`)
	buf.Write(([]byte)((fmt.Sprintf(format, args...)))) //@ diag(`Use fmt.Fprintf`)
	buf.WriteString(fmt.Sprint(args))                   //@ diag(`Use fmt.Fprint`)
}
