package linters

// honorsComments: the comments of other tools that suppress findings do so in
// this run.
var honorsComments bool

// HonorComments sets whether a linter that reads suppression comments by itself,
// as unused does with //lint:ignore U1000, follows them. Like Configure, it must
// not be called during a run.
func HonorComments(honor bool) {
	mu.Lock()
	defer mu.Unlock()
	honorsComments = honor
}
