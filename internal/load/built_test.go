package load

import (
	"testing"
	"testing/synctest"
)

func TestBuiltWaitsForCgo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		step := make(chan struct{})
		p := &Package{cgoStep: step}
		got := make(chan Built)
		go func() { got <- p.Built() }()
		synctest.Wait()
		select {
		case <-got:
			t.Fatal("Built returned before the cgo step ended")
		default:
		}
		p.built = Built{Compiled: true}
		close(step)
		if !(<-got).Compiled {
			t.Error("Built returned what was there before the cgo step ended")
		}
	})
}
