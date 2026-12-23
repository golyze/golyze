package cli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
)

// isConfigEntry reports whether an argument of golyze approve is about a
// configuration, such as golyze.yaml:errcheck/unchecked-error or, for one that is
// new or gone, golyze.yaml. With --config the file can have any name.
func isConfigEntry(entry, cfgPath string) bool {
	_, ok := baseline.ConfigFile(entry)
	whole := !strings.Contains(entry, ":")
	return ok && (!whole || cfgPath != "" || filepath.Ext(entry) == filepath.Ext(config.FileName))
}

// approveConfig accepts one change of a configuration of the module that the
// baseline does not have, and returns the path of the new file. It needs no
// lint: the files say it all.
func approveConfig(o engine.Options, module, entry, reason string) (string, error) {
	record, err := baseline.Load(module)
	if err != nil {
		return "", err
	}
	if len(record.Summarized()) == 0 {
		return "", fmt.Errorf("the baseline has no configuration to compare with; the first ones are recorded by golyze baseline record --rules %s,%s", linters.NewSuppression, linters.WeakenedConfig)
	}
	var paths []string
	if every := o.Config; every != nil {
		paths = []string{every.Path}
	} else {
		file, _ := baseline.ConfigFile(entry)
		// Only one that applies to the files beside it: another name has no effect.
		path := filepath.Join(module, filepath.FromSlash(file))
		if o.Configs.Path(filepath.Dir(path)) == path {
			paths = []string{path}
		}
	}
	used, changes, err := engine.ConfigChanges(o, module, paths, record)
	if err != nil {
		return "", err
	}
	for _, c := range changes {
		if c.Entry != entry {
			continue
		}
		at := c.File
		if now := used[c.File]; now != nil && c.Line > 0 && c.Source == now.Path {
			at = fmt.Sprintf("%s:%d", c.File, c.Line)
		}
		return baseline.ApproveConfig(module, c, at, reason)
	}
	return "", fmt.Errorf("no configuration has the change %q without an approval, so there is nothing to approve", entry)
}
