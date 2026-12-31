<!-- Generated, do not edit: go test ./internal/doctest -run TestRulesPage -update -->

# Recommended rules

These rules are in `golyze:recommended`, which applies without a `.golyze.yaml`. Each is about a mistake, and this page shows code with it and without. [`golyze explain <rule>`](cli-explain.md) prints the same. [Presets](configuration.md#presets) says how the rules were chosen, and [Rules](rules.md) lists every rule of golyze.

## `golyze/suppression-reason`

Report a //golyze:ignore comment without a reason.

Without a reason, nobody can tell later whether the comment still holds, or whether it was only there to get past the finding. Write the reason after the rule.

Reported:

```go
func yield() {
	time.Sleep(1) //golyze:ignore staticcheck/SA1004
}
```

Not reported:

```go
func yield() {
	time.Sleep(1) //golyze:ignore staticcheck/SA1004 any sleep will do to let other goroutines run
}
```

## `golyze/foreign-suppression`

Report a //nolint of golangci-lint, or a //lint:ignore of staticcheck.

golyze does not honor the comments of golangci-lint and staticcheck, so this one hides nothing. A reader takes the finding for settled although no tool looks at the comment. Fix the code, or write a `//golyze:ignore` comment with the rule and the reason. A repository that still runs the other linter can allow its comments.

Reported:

```go
func clean(path string) {
	os.Remove(path) //nolint:errcheck
}
```

Not reported:

```go
func clean(path string) error {
	return os.Remove(path)
}
```

## `golyze/scanner-err-in-loop`

Report Scanner.Err checked only inside the Scan loop.

A read error or a line over 64 KiB ends the loop, so a check inside it does not see the error. The function then returns part of the lines as if they were all. Check `Err` after the loop.

Reported:

```go
func lines(r io.Reader) ([]string, error) {
	var out []string
	s := bufio.NewScanner(r)
	for s.Scan() {
		if err := s.Err(); err != nil {
			return nil, err
		}
		out = append(out, s.Text())
	}
	return out, nil
}
```

Not reported:

```go
func lines(r io.Reader) ([]string, error) {
	var out []string
	s := bufio.NewScanner(r)
	for s.Scan() {
		out = append(out, s.Text())
	}
	return out, s.Err()
}
```

## `golyze/json-trailing-input`

Report Decoder.More used to find input after a JSON value.

Outside an array or object, `More` returns false when the next character is `]` or `}`. The function therefore accepts `{"a":1}}` as if nothing came after the value. Read the next token and expect `io.EOF`.

Reported:

```go
func decode(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("more than one value")
	}
	return nil
}
```

Not reported:

```go
func decode(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("more than one value")
	}
	return nil
}
```

## `govet/appends`

Check for missing values after append.

`append` without values returns the slice as it was. Mostly the value to add was forgotten.

Reported:

```go
func add(names []string, name string) []string {
	names = append(names)
	return names
}
```

Not reported:

```go
func add(names []string, name string) []string {
	names = append(names, name)
	return names
}
```

## `govet/asmdecl`

Report mismatches between assembly files and Go declarations.

The assembly reads or writes its arguments at offsets that do not fit the Go declaration, so it works on the wrong bytes. The compiler does not check that. Correct the offset or the size.

Reported:

```text
func add(a, b int64) int64

// add_amd64.s
#include "textflag.h"

TEXT ·add(SB), NOSPLIT, $0-24
	MOVQ a+0(FP), AX
	ADDQ b+4(FP), AX
	MOVQ AX, ret+16(FP)
	RET
```

Not reported:

```text
func add(a, b int64) int64

// add_amd64.s
#include "textflag.h"

TEXT ·add(SB), NOSPLIT, $0-24
	MOVQ a+0(FP), AX
	ADDQ b+8(FP), AX
	MOVQ AX, ret+16(FP)
	RET
```

## `govet/assign`

Check for useless assignments.

Assigning a variable to itself does nothing. Mostly a field and a parameter have the same name, and the field was meant.

Reported:

```go
type server struct{ addr string }

func (s *server) setAddr(addr string) {
	addr = addr
}
```

Not reported:

```go
type server struct{ addr string }

func (s *server) setAddr(addr string) {
	s.addr = addr
}
```

## `govet/cgocall`

Detect some violations of the cgo pointer passing rules.

C code must not get a Go map, channel, function or slice, since it cannot work with their Go representation. The address of a slice variable is the address of its header, not of the data. Pass the address of the first element.

Reported:

```go
// static void fill(void *p, int n) {}
import "C"

import "unsafe"

func fill(buf []byte) {
	C.fill(unsafe.Pointer(&buf), C.int(len(buf)))
}
```

Not reported:

```go
// static void fill(void *p, int n) {}
import "C"

import "unsafe"

func fill(buf []byte) {
	C.fill(unsafe.Pointer(unsafe.SliceData(buf)), C.int(len(buf)))
}
```

## `govet/defers`

Report common mistakes in defer statements.

The arguments of a deferred call are evaluated at the `defer` statement. `time.Since` therefore runs at the start of the function, and the duration is always close to zero. Put the call into a function.

Reported:

```go
func handle(record func(time.Duration)) {
	start := time.Now()
	defer record(time.Since(start))
	time.Sleep(time.Second)
}
```

Not reported:

```go
func handle(record func(time.Duration)) {
	start := time.Now()
	defer func() { record(time.Since(start)) }()
	time.Sleep(time.Second)
}
```

## `govet/framepointer`

Report assembly that clobbers the frame pointer before saving it.

BP holds the frame pointer of the caller. Profilers and tracers follow it to unwind the stack, so assembly that overwrites it gives them wrong stacks, or makes them read memory that is not there. Use another register, or save BP first.

Reported:

```text
func zero()

// zero_amd64.s
#include "textflag.h"

TEXT ·zero(SB), NOSPLIT, $0-0
	MOVQ $0, BP
	RET
```

Not reported:

```text
func zero()

// zero_amd64.s
#include "textflag.h"

TEXT ·zero(SB), NOSPLIT, $0-0
	MOVQ $0, AX
	RET
```

## `govet/httpresponse`

Check for mistakes using HTTP responses.

When the request fails, the response is nil, and `resp.Body` panics before the error is checked. Check the error first.

Reported:

```go
func fetch(url string) ([]byte, error) {
	resp, err := http.Get(url)
	defer resp.Body.Close()
	if err != nil {
		return nil, err
	}
	return io.ReadAll(resp.Body)
}
```

Not reported:

```go
func fetch(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}
```

## `govet/sigchanyzer`

Check for unbuffered channel of os.Signal.

`signal.Notify` does not wait for a receiver. A signal that arrives while nobody receives from an unbuffered channel is lost. Give the channel room for one.

Reported:

```go
func wait() {
	c := make(chan os.Signal)
	signal.Notify(c, os.Interrupt)
	<-c
}
```

Not reported:

```go
func wait() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	<-c
}
```

## `govet/sortslice`

Check the argument type of sort.Slice.

`sort.Slice` takes any value, and panics when it is not a slice. Pass the slice itself, not a pointer to it.

Reported:

```go
func sorted(ids []int) {
	sort.Slice(&ids, func(i, j int) bool { return ids[i] < ids[j] })
}
```

Not reported:

```go
func sorted(ids []int) {
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
}
```

## `govet/unmarshal`

Report passing non-pointer or non-interface values to unmarshal.

`json.Unmarshal` gets a copy and cannot fill the variable. It returns an error on every call. Pass a pointer.

Reported:

```go
type config struct{ Addr string }

func parse(data []byte) (config, error) {
	var c config
	err := json.Unmarshal(data, c)
	return c, err
}
```

Not reported:

```go
type config struct{ Addr string }

func parse(data []byte) (config, error) {
	var c config
	err := json.Unmarshal(data, &c)
	return c, err
}
```

## `staticcheck/SA1000`

Invalid regular expression.

The pattern does not compile, so `MustCompile` panics as soon as the program starts, and `Compile` returns an error every time. Go has no lookahead and no backreferences.

The preset leaves the rule out of test files.

Reported:

```go
var word = regexp.MustCompile(`foo(?!bar)`)
```

Not reported:

```go
var word = regexp.MustCompile(`foo\b`)
```

## `staticcheck/SA1001`

Invalid template.

The template does not parse, so `template.Must` panics as soon as the program starts, and `Parse` returns an error every time.

Reported:

```go
var page = template.Must(template.New("page").Parse("Hello {{.Name}"))
```

Not reported:

```go
var page = template.Must(template.New("page").Parse("Hello {{.Name}}"))
```

## `staticcheck/SA1002`

Invalid format in time.Parse.

A layout shows how the reference time, Mon Jan 2 15:04:05 2006, is written. Another date is no layout, and parsing fails whatever the input.

Reported:

```go
func day(s string) (time.Time, error) {
	return time.Parse("12/31/2006", s)
}
```

Not reported:

```go
func day(s string) (time.Time, error) {
	return time.Parse("01/02/2006", s)
}
```

## `staticcheck/SA1004`

Suspiciously small untyped constant in time.Sleep.

A number without a unit counts nanoseconds, so this waits for 5 ns and not for 5 seconds. Multiply by the unit.

Reported:

```go
func retry() {
	time.Sleep(5)
}
```

Not reported:

```go
func retry() {
	time.Sleep(5 * time.Second)
}
```

## `staticcheck/SA1005`

Invalid first argument to exec.Command.

`exec.Command` starts a program and no shell, so it looks for a program whose name has the spaces in it, and fails. Pass each argument on its own.

Reported:

```go
func list() error {
	return exec.Command("ls -l").Run()
}
```

Not reported:

```go
func list() error {
	return exec.Command("ls", "-l").Run()
}
```

## `staticcheck/SA1007`

Invalid URL in net/url.Parse.

The constant is no valid URL, so `url.Parse` returns an error on every call.

Reported:

```go
func endpoint() (*url.URL, error) {
	return url.Parse("://example.com/api")
}
```

Not reported:

```go
func endpoint() (*url.URL, error) {
	return url.Parse("https://example.com/api")
}
```

## `staticcheck/SA1010`

(\*regexp.Regexp).FindAll called with n == 0, which will always return zero results.

The last argument is the largest number of matches, so 0 finds nothing, whatever the text. Pass -1 for all.

Reported:

```go
var digits = regexp.MustCompile(`\d+`)

func numbers(s string) []string {
	return digits.FindAllString(s, 0)
}
```

Not reported:

```go
var digits = regexp.MustCompile(`\d+`)

func numbers(s string) []string {
	return digits.FindAllString(s, -1)
}
```

## `staticcheck/SA1011`

Various methods in the 'strings' package expect valid UTF-8, but invalid input is provided.

`strings.Trim` and its relatives take a set of characters. A byte like `\xff` alone is no character in UTF-8, so the set does not have the byte that was meant. Use a function that works on whole strings.

The preset leaves the rule out of test files.

Reported:

```go
func trim(s string) string {
	return strings.TrimLeft(s, "\xff")
}
```

Not reported:

```go
func trim(s string) string {
	return strings.TrimPrefix(s, "\xff")
}
```

## `staticcheck/SA1013`

Io.Seeker.Seek is being called with the whence constant as the first argument, but it should be the second.

The offset comes first and `whence` second. With the two swapped, `io.SeekEnd` counts as an offset of 2, so this goes to byte 2 of the file and not to its end.

Reported:

```go
func end(f io.Seeker) (int64, error) {
	return f.Seek(io.SeekEnd, 0)
}
```

Not reported:

```go
func end(f io.Seeker) (int64, error) {
	return f.Seek(0, io.SeekEnd)
}
```

## `staticcheck/SA1016`

Trapping a signal that cannot be trapped.

The system does not deliver `SIGKILL` and `SIGSTOP` to the process, so this never receives anything, and the cleanup never runs. Use a signal that a process can handle, such as `SIGTERM`.

Reported:

```go
func onStop(c chan os.Signal) {
	signal.Notify(c, os.Interrupt, os.Kill)
}
```

Not reported:

```go
func onStop(c chan os.Signal) {
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
}
```

## `staticcheck/SA1018`

Strings.Replace called with n == 0, which does nothing.

The last argument is how many to replace, so 0 returns the string as it was. Use `ReplaceAll`.

Reported:

```go
func slug(s string) string {
	return strings.Replace(s, " ", "-", 0)
}
```

Not reported:

```go
func slug(s string) string {
	return strings.ReplaceAll(s, " ", "-")
}
```

## `staticcheck/SA1020`

Using an invalid host:port pair with a net.Listen-related function.

The address needs a colon before the port, also without a host. Without it, listening fails every time.

Reported:

```go
func serve() error {
	return http.ListenAndServe("8080", nil)
}
```

Not reported:

```go
func serve() error {
	return http.ListenAndServe(":8080", nil)
}
```

## `staticcheck/SA1023`

Modifying the buffer in an io.Writer implementation.

The slice belongs to the caller of `Write`, who can go on using it, and would find other data there. Work on a copy.

Reported:

```go
type upper struct{ w io.Writer }

func (u upper) Write(p []byte) (int, error) {
	for i := range p {
		p[i] = p[i] &^ 0x20
	}
	return u.w.Write(p)
}
```

Not reported:

```go
type upper struct{ w io.Writer }

func (u upper) Write(p []byte) (int, error) {
	q := make([]byte, len(p))
	for i := range p {
		q[i] = p[i] &^ 0x20
	}
	return u.w.Write(q)
}
```

## `staticcheck/SA1025`

It is not possible to use (\*time.Timer).Reset's return value correctly.

When `Reset` returns, the timer is running again. A receive that is meant to drain the old value then takes the new one, or waits for it. Call `Stop` before `Reset`.

Reported:

```go
func restart(t *time.Timer) {
	if !t.Reset(time.Second) {
		<-t.C
	}
}
```

Not reported:

```go
func restart(t *time.Timer) {
	t.Stop()
	t.Reset(time.Second)
}
```

## `staticcheck/SA1030`

Invalid argument in call to a strconv function.

The function does not take this base or size, so it returns an error on every call. In `ParseInt`, the base comes before the number of bits.

The preset leaves the rule out of test files.

Reported:

```go
func id(s string) (int64, error) {
	return strconv.ParseInt(s, 64, 10)
}
```

Not reported:

```go
func id(s string) (int64, error) {
	return strconv.ParseInt(s, 10, 64)
}
```

## `staticcheck/SA1031`

Overlapping byte slices passed to an encoder.

The encoder writes more bytes than it has read, so with one slice for both it overwrites input that it still needs. Encode into another slice.

Reported:

```go
func encode(buf []byte) {
	hex.Encode(buf, buf)
}
```

Not reported:

```go
func encode(buf []byte) []byte {
	out := make([]byte, hex.EncodedLen(len(buf)))
	hex.Encode(out, buf)
	return out
}
```

## `staticcheck/SA2003`

Deferred Lock right after locking, likely meant to defer Unlock instead.

The deferred call locks a second time and the lock is never released. The function hangs when it returns. `Unlock` was meant.

Reported:

```go
var (
	mu sync.Mutex
	n  int
)

func add() {
	mu.Lock()
	defer mu.Lock()
	n++
}
```

Not reported:

```go
var (
	mu sync.Mutex
	n  int
)

func add() {
	mu.Lock()
	defer mu.Unlock()
	n++
}
```

## `staticcheck/SA3001`

Assigning to b.N in benchmarks distorts the results.

The testing package chooses `b.N` and divides the time by it. A benchmark that sets it reports a wrong time for each operation. Run the loop as often as the package says.

Reported:

```go
func BenchmarkRepeat(b *testing.B) {
	b.N = 1000
	for i := 0; i < b.N; i++ {
		strings.Repeat("a", 100)
	}
}
```

Not reported:

```go
func BenchmarkRepeat(b *testing.B) {
	for b.Loop() {
		strings.Repeat("a", 100)
	}
}
```

## `staticcheck/SA4005`

Field assignment that will never be observed. Did you mean to use a pointer receiver?.

A method with a value receiver works on a copy, so the assignment is gone when it returns. Use a pointer receiver.

Reported:

```go
type server struct{ addr string }

func (s server) setAddr(addr string) {
	s.addr = addr
}
```

Not reported:

```go
type server struct{ addr string }

func (s *server) setAddr(addr string) {
	s.addr = addr
}
```

## `staticcheck/SA4008`

The variable in the loop condition never changes, are you incrementing the wrong variable?.

The loop changes another variable than its condition reads, so it never ends, or fails at an index that is out of range.

Reported:

```go
func sum(rows [][]int) int {
	n := 0
	for i := 0; i < len(rows); i++ {
		for j := 0; j < len(rows[i]); i++ {
			n += rows[i][j]
		}
	}
	return n
}
```

Not reported:

```go
func sum(rows [][]int) int {
	n := 0
	for i := 0; i < len(rows); i++ {
		for j := 0; j < len(rows[i]); j++ {
			n += rows[i][j]
		}
	}
	return n
}
```

## `staticcheck/SA4012`

Comparing a value against NaN even though no value is equal to NaN.

NaN is not equal to anything, itself included, so the condition is always false. Use `math.IsNaN`.

The preset leaves the rule out of test files.

Reported:

```go
func valid(x float64) bool {
	if x == math.NaN() {
		return false
	}
	return true
}
```

Not reported:

```go
func valid(x float64) bool {
	return !math.IsNaN(x)
}
```

## `staticcheck/SA4013`

Negating a boolean twice (!!b) is the same as writing b. This is either redundant, or a typo.

Two negations cancel each other out. Mostly one of them is a typo, and the condition is the opposite of what was meant.

Reported:

```go
func skip(ready bool) bool {
	return !!ready
}
```

Not reported:

```go
func skip(ready bool) bool {
	return !ready
}
```

## `staticcheck/SA4014`

An if/else if chain has repeated conditions and no side-effects; if the condition didn't match the first time, it won't match the second time, either.

The second branch has the condition of the first and never runs. Mostly the condition was copied and not changed.

Reported:

```go
func sign(n int) string {
	if n > 0 {
		return "+"
	} else if n > 0 {
		return "-"
	}
	return ""
}
```

Not reported:

```go
func sign(n int) string {
	if n > 0 {
		return "+"
	} else if n < 0 {
		return "-"
	}
	return ""
}
```

## `staticcheck/SA4015`

Calling functions like math.Ceil on floats converted from integers doesn't do anything useful.

The division of two integers has already dropped the fraction, so there is nothing left to round up. Convert before the division.

Reported:

```go
func pages(items, size int) int {
	return int(math.Ceil(float64(items / size)))
}
```

Not reported:

```go
func pages(items, size int) int {
	return int(math.Ceil(float64(items) / float64(size)))
}
```

## `staticcheck/SA4017`

Discarding the return values of a function without side effects, making the call pointless.

The function changes nothing and only returns a result, which the code throws away. Strings cannot be changed in place: use what the call returns.

The preset leaves the rule out of test files.

Reported:

```go
func clean(s string) string {
	strings.TrimSpace(s)
	return s
}
```

Not reported:

```go
func clean(s string) string {
	return strings.TrimSpace(s)
}
```

## `staticcheck/SA4020`

Unreachable case clause in a type switch.

The cases are tried in order, and an earlier one already matches every value of this one. Put the more specific type first.

Reported:

```go
type notFound struct{}

func (notFound) Error() string { return "not found" }

func status(v any) int {
	switch v.(type) {
	case error:
		return 500
	case notFound:
		return 404
	}
	return 200
}
```

Not reported:

```go
type notFound struct{}

func (notFound) Error() string { return "not found" }

func status(v any) int {
	switch v.(type) {
	case notFound:
		return 404
	case error:
		return 500
	}
	return 200
}
```

## `staticcheck/SA4022`

Comparing the address of a variable against nil.

The address of a variable is never nil, so the condition is always false. Compare the pointer itself.

Reported:

```go
func name(p *string) string {
	if &p == nil {
		return ""
	}
	return *p
}
```

Not reported:

```go
func name(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
```

## `staticcheck/SA4024`

Checking for impossible return value from a builtin function.

A length is never negative, so the condition is always false and the empty case is not handled.

Reported:

```go
func first(names []string) string {
	if len(names) < 0 {
		return ""
	}
	return names[0]
}
```

Not reported:

```go
func first(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return names[0]
}
```

## `staticcheck/SA4027`

(\*net/url.URL).Query returns a copy, modifying it doesn't change the URL.

`Query` parses the URL again and returns a new map, so the URL does not get the parameter. Change the map and assign it to `RawQuery`.

Reported:

```go
func withPage(u *url.URL, page string) {
	u.Query().Set("page", page)
}
```

Not reported:

```go
func withPage(u *url.URL, page string) {
	q := u.Query()
	q.Set("page", page)
	u.RawQuery = q.Encode()
}
```

## `staticcheck/SA4028`

X % 1 is always zero.

Every integer can be divided by 1, so the remainder is always 0.

The preset leaves the rule out of test files.

Reported:

```go
func odd(n int) bool {
	return n%1 != 0
}
```

Not reported:

```go
func odd(n int) bool {
	return n%2 != 0
}
```

## `staticcheck/SA4029`

Ineffective attempt at sorting slice.

`sort.StringSlice` is a type and not a function. The conversion sorts nothing. Call `sort.Strings` or `slices.Sort`.

Reported:

```go
func sorted(names []string) []string {
	names = sort.StringSlice(names)
	return names
}
```

Not reported:

```go
func sorted(names []string) []string {
	sort.Strings(names)
	return names
}
```

## `staticcheck/SA4030`

Ineffective attempt at generating random number.

The upper limit is not one of the results, so `Intn(1)` always returns 0. Pass 2 for 0 or 1.

Reported:

```go
func coin() bool {
	return rand.Intn(1) == 1
}
```

Not reported:

```go
func coin() bool {
	return rand.Intn(2) == 1
}
```

## `staticcheck/SA5000`

Assignment to nil map.

A map that was only declared is nil, and writing to it panics. Create it with `make` first.

Reported:

```go
func index(names []string) map[string]int {
	var m map[string]int
	for i, name := range names {
		m[name] = i
	}
	return m
}
```

Not reported:

```go
func index(names []string) map[string]int {
	m := make(map[string]int)
	for i, name := range names {
		m[name] = i
	}
	return m
}
```

## `staticcheck/SA5003`

Defers in infinite loops will never execute.

A deferred call runs when the function returns and not at the end of an iteration. This loop never returns, so the connections stay open until the process runs out of them. Move the body into a function.

Reported:

```go
func serve(conns chan net.Conn, handle func(net.Conn)) {
	for {
		conn := <-conns
		defer conn.Close()
		handle(conn)
	}
}
```

Not reported:

```go
func serve(conns chan net.Conn, handle func(net.Conn)) {
	for {
		serveOne(<-conns, handle)
	}
}

func serveOne(conn net.Conn, handle func(net.Conn)) {
	defer conn.Close()
	handle(conn)
}
```

## `staticcheck/SA5005`

The finalizer references the finalized object, preventing garbage collection.

The finalizer holds a reference to the object, so the garbage collector never frees it and the finalizer never runs. Use the argument that the finalizer gets.

Reported:

```go
type handle struct{ fd int }

func (h *handle) close() {}

func open(fd int) *handle {
	h := &handle{fd: fd}
	release := func(*handle) { h.close() }
	runtime.SetFinalizer(h, release)
	return h
}
```

Not reported:

```go
type handle struct{ fd int }

func (h *handle) close() {}

func open(fd int) *handle {
	h := &handle{fd: fd}
	release := func(h *handle) { h.close() }
	runtime.SetFinalizer(h, release)
	return h
}
```

## `staticcheck/SA5007`

Infinite recursive call.

The function calls itself on every path, so it never returns, and the program ends when the stack is full. Mostly a method was meant to call the one of a field.

Reported:

```go
type cache struct{ store map[string]string }

func (c *cache) get(key string) string {
	return c.get(key)
}
```

Not reported:

```go
type cache struct{ store map[string]string }

func (c *cache) get(key string) string {
	return c.store[key]
}
```

## `staticcheck/SA9008`

Else branch of a type assertion is probably not reading the right value.

In the `else` branch, the new variable hides the outer one and has the zero value of the type, so the message says `int` whatever was passed. Give the new variable another name.

Reported:

```go
func number(v any) (int, error) {
	if v, ok := v.(int); ok {
		return v, nil
	} else {
		return 0, fmt.Errorf("unexpected type %T", v)
	}
}
```

Not reported:

```go
func number(v any) (int, error) {
	n, ok := v.(int)
	if !ok {
		return 0, fmt.Errorf("unexpected type %T", v)
	}
	return n, nil
}
```

## `staticcheck/SA9010`

Returned function should be called in defer.

The function does its work at once and returns another one, which is to run at the end and is never called. Add the second pair of parentheses.

Reported:

```go
func trace(name string) func() {
	start := time.Now()
	return func() { log.Print(name, " took ", time.Since(start)) }
}

func handle() {
	defer trace("handle")
}
```

Not reported:

```go
func trace(name string) func() {
	start := time.Now()
	return func() { log.Print(name, " took ", time.Since(start)) }
}

func handle() {
	defer trace("handle")()
}
```
