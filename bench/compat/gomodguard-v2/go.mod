module example.com/guarded

go 1.24

require (
	example.com/allowed v1.0.0
	example.com/org/one v1.0.0
	example.com/re-one v1.0.0
	example.com/fresh v1.2.0
	example.com/stale v0.5.0
	example.com/unlisted v1.0.0
	example.com/homedir v1.0.0
	example.com/banned/one v1.0.0
	example.com/legacy-one v1.0.0
	example.com/old v1.1.0
	example.com/new v1.2.0
	example.com/advised v1.0.0
	example.com/forked v1.0.0
)

replace (
	example.com/allowed => ./deps/allowed
	example.com/org/one => ./deps/orgone
	example.com/re-one => ./deps/regex
	example.com/fresh => ./deps/fresh
	example.com/stale => ./deps/stale
	example.com/unlisted => ./deps/unlisted
	example.com/homedir => ./deps/homedir
	example.com/banned/one => ./deps/banned
	example.com/legacy-one => ./deps/legacy
	example.com/old => ./deps/old
	example.com/new => ./deps/new
	example.com/advised => ./deps/advised
	example.com/forked => ./deps/forked
)
