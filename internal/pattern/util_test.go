package pattern

import "os"

func writeFile(p, s string) error { return os.WriteFile(p, []byte(s), 0o644) }

func messages(found []Finding) []string {
	var out []string
	for _, f := range found {
		out = append(out, f.Message)
	}
	return out
}
