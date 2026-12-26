module github.com/golyze/golyze

go 1.27

toolchain go1.28rc1

require (
	github.com/alingse/nilnesserr v0.2.0
	github.com/google/licensecheck v0.3.1
	github.com/ldez/exptostd v0.4.5
	github.com/macabu/inamedparam v0.2.0
	github.com/nishanths/exhaustive v0.18.0
	github.com/rogpeppe/go-internal v1.16.0
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	go.yaml.in/yaml/v3 v3.0.6
	golang.org/x/exp/typeparams v0.0.0-20260811152304-ee035b5b010f
	golang.org/x/mod v0.44.0
	golang.org/x/sys v0.51.0
	golang.org/x/tools v0.54.0
	google.golang.org/protobuf v1.36.12
	gopkg.in/yaml.v3 v3.0.1
	honnef.co/go/tools v0.8.2
)

require (
	github.com/BurntSushi/toml v1.6.0 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/tools/go/expect v0.1.1-deprecated // indirect
	gopkg.in/check.v1 v1.0.0-20190902080502-41f04d3bba15 // indirect
)

replace honnef.co/go/tools => ./internal/third_party/honnef
