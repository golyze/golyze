package engine

// GoModules returns the directories of dirs that hold a Go rule module.
func GoModules(dirs []string) []string { return goModules(dirs) }
