package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
)

// canRecord returns an error when recordMigrated could not add to the baselines
// that the modules have.
func canRecord(modules []string) error {
	var errs []error
	for _, module := range modules {
		_, err := baseline.Load(module)
		errs = append(errs, err, baseline.InPlace(module))
	}
	return errors.Join(errs...)
}

// recordMigrated records what golyze run finds in dir after a migration that
// wrote the configuration out. It lints again rather than taking the findings of
// the migration, whose files were not on disk yet and all had one configuration.
func recordMigrated(dir, out string, stderr io.Writer) (err error) {
	defer func() {
		if err != nil {
			err = errors.Join(err, errors.New("the findings are not in the baseline; run golyze baseline record once this is solved"))
		}
	}()
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	lookup := config.Nearest(engine.Presets)
	if lookup.Path(dir) != out {
		// golyze run needs it as --config.
		cfg, err := config.Load(out, engine.Presets)
		if err != nil {
			return err
		}
		lookup = config.Every(cfg)
	}
	found, err := findUnrecorded(engine.Options{Dir: dir, Config: lookup.Every(), Configs: lookup, Warn: stderr}, stderr)
	if err != nil {
		return err
	}
	above, err := found.above(recordOnly(nil))
	if err != nil {
		return err
	}
	files, err := approve(above)
	for _, f := range files {
		fmt.Fprintf(stderr, "Recorded %s in %s, which golyze run leaves out from now on.\n", countOf(f.recorded), relativeTo(dir)(f.path))
	}
	if err != nil {
		return err
	}
	if found.writeUnrecordable(stderr, relativeTo(dir)) == 3 {
		return errors.New("golyze could not analyze all of the code")
	}
	return nil
}
