package cli

import ("testing"
"fmt")

func TestFault(t *testing.T) {
	t.Fatal(fmt.Sprintf("%d", "x"))
}
