// Command lastrun prints a GitHub Actions warning for each scheduled workflow
// whose last run failed or that stopped running. It never fails, because a pull request cannot repair one.
package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/scheduled"
)

func main() {
	g, err := scheduled.FromEnv()
	if err != nil {
		warn("", err.Error())
		return
	}
	checks, err := scheduled.Checks(".github/workflows")
	if err != nil {
		warn("", err.Error())
		return
	}
	for _, c := range checks {
		switch problem, err := g.LastRun(c, time.Now()); {
		case err != nil:
			warn(c.File, "Could not tell when it last ran: "+err.Error())
		case problem != "":
			warn(c.File, problem)
		default:
			fmt.Println(c.File + ": nothing to warn about")
		}
	}
}

func warn(file, message string) {
	// GitHub ends a workflow command at the first line break.
	message = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(message)
	fmt.Printf("::warning title=Scheduled check %s::%s\n", file, message)
}
