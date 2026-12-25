module github.com/golyze/golyze/rules

go 1.26.0

require (
	github.com/golyze/golyze/hint v0.0.0
	golang.org/x/tools v0.54.0
)

require (
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
)

replace github.com/golyze/golyze/hint => ../../hint
