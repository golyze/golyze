// Package needs has code that a condition in needs.go could overlook, as the upstream
// test data of each check has only the usual forms.
package needs

import (
	"log"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"
)

type conn struct{ n int }

func must(c *conn) int { panic("not implemented") }

func (c *conn) must() int { panic("not implemented") }

func forever(yield func(int) bool) {
	for {
		yield(1)
	}
}

type box[T any] struct{ v T }

func (b *box[T]) fail() int { panic("not implemented") }

func fail[T any](v T) T { panic("not implemented") }

// SA4008

func loopAssign(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		v := must(c)
		println(v)
	}
}

func loopSend(c *conn, n int, out chan int) {
	for i := 0; i < n; i++ { // want SA4008
		out <- must(c)
	}
}

func loopArg(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		println((must)(c) + 1)
	}
}

func loopMethodExpr(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		_ = (*conn).must(c)
	}
}

func loopVar(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		var v = c.must()
		println(v)
	}
}

func loopIncDec(c *conn, n int, a []int) {
	for i := 0; i < n; i++ { // want SA4008
		a[c.must()]++
	}
}

func loopDefer(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		defer println(must(c))
	}
}

func loopGo(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		go println(must(c))
	}
}

func loopIf(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		if must(c) > 0 {
			println(i)
		}
	}
}

func loopIfInit(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		if v := must(c); v > 0 {
			println(v)
		}
	}
}

func loopRange(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		for range must(c) {
			println(i)
		}
	}
}

func loopRangeFunc(n int) {
	for i := 0; i < n; i++ {
		for v := range forever {
			println(v)
		}
	}
}

func loopNested(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		for j := must(c); j < n; j += 2 {
			println(j)
		}
	}
}

func loopNestedCond(c *conn, n int) {
	for i := 0; i < n; i++ { // want SA4008
		for j := 0; j < must(c); j += 2 {
			println(j)
		}
	}
}

func loopCond(c *conn) {
	for i := 0; i < must(c); i++ { // want SA4008
		println(i)
	}
}

func loopGeneric(n int) {
	for i := 0; i < n; i++ { // want SA4008
		println(fail(i))
	}
}

func loopGenericMethod(n int, b *box[int]) {
	for i := 0; i < n; i++ {
		b.fail()
	}
}

func loopSwitch(n int) {
	for i := 0; i < n; i++ { // want SA4008
		switch {
		case n > 5:
			return
		default:
			os.Exit(1)
		}
	}
}

func loopGoto(n int) {
	for i := 0; i < n; i++ { // want SA4008
		goto done
	}
done:
	println(n)
}

func loopLit(c *conn) func(int) {
	return func(n int) {
		for i := 0; i < n; i++ { // want SA4008
			println(must(c))
		}
	}
}

func loopParen(n, j int) {
	for i := 0; i < n; (j)++ { // want SA4008
		println(i)
	}
}

func recursing(n int) {
	for i := 0; i < n; i++ { // want SA4008
		stops(n)
	}
}

func stops(n int) {
	recursing2(n)
	os.Exit(n)
}

func recursing2(n int) {
	if n > 0 {
		for i := 0; i < n; i++ { // want SA4008
			stops(n)
		}
	}
}

// SA5000

type table map[string]int

func mapNil() {
	var m map[string]int = nil
	m["a"] = 1 // want SA5000
}

func mapNilParen() {
	var m = (table)((nil))
	m["a"]++ // want SA5000
}

func mapCleared() {
	m := map[string]int{}
	m["a"] = 1
	m = nil
	m["b"] = 2 // want SA5000
}

func mapClearedPair(n int) {
	m := map[string]int{}
	m, n = nil, 1
	m["b"] += n // want SA5000
}

func mapConverted() {
	m := map[string]int(nil)
	m["a"] = 1 // want SA5000
}

func mapDirect() {
	(map[string]int(nil))["a"] = 1 // want SA5000
}

func mapDirectTwice() {
	table(map[string]int(nil))["a"] = 1 // want SA5000
}

func nilMapFromNew() {
	m := *new(table)
	m["a"] = 1 // want SA5000
}

func nilMapThroughNew() {
	p := (new)(map[string]int)
	m := *p
	m["a"] = 1 // want SA5000
}

func mapPointer() {
	m := new(table)
	(*m)["a"] = 1 // want SA5000
}

func mapAsserted(x any) {
	m, _ := x.(table)
	m["a"] = 1
}

func mapReassigned(m table) {
	if m != nil {
		return
	}
	m["a"] = 1
}

func mapPhi(b bool) {
	var m table
	if b {
		m = nil
	}
	m["a"] = 1 // want SA5000
}

func mapCopied() {
	var a map[string]int
	b := a
	c := table(b)
	c["a"] = 1
}

func mapResult(ch chan int) (m, k table) {
	select {
	case m["a"] = <-ch: // want SA5000
	}
	return
}

func mapRange(s []int) {
	var m map[int]int
	for m[1] = range s { // want SA5000
	}
	for _, m[2] = range s { // want SA5000
	}
}

func mapLit() {
	func() {
		var m table = nil
		m["a"] = 1 // want SA5000
	}()
}

func mapLitResult() {
	func() (m table) {
		m["a"] = 1 // want SA5000
		return
	}()
}

func mapParen() {
	var m table
	(m)["a"] = 1 // want SA5000
	((m)["a"])++ // want SA5000
}

func mapLocalType() {
	type local = map[int]bool
	var m local
	m[1] = true // want SA5000
}

func mapIfInit(x any) {
	if m := table(nil); x != nil {
		m["a"] = 1 // want SA5000
	}
}

// SA4005

type point struct {
	x, y int
	a    [2]int
}

func (p point) set()      { p.x = 1 }         // want SA4005
func (p point) setParen() { (p).x = 1 }       // want SA4005
func (p point) setPair()  { p.x, p.y = 1, 2 } // want SA4005 SA4005
func (p point) count()    { p.y++ }           // want SA4005
func (p point) rng(s []int) {
	for p.x = range s { // want SA4005
	}
}
func (p point) rngValue(s []int) {
	for _, p.x = range s { // want SA4005
	}
}
func (p point) recv(ch chan int) {
	select {
	case p.x = <-ch: // want SA4005
	}
}
func (p point) recvOK(ch chan int, ok bool) {
	select {
	case p.x, ok = <-ch: // want SA4005
	}
	println(ok)
}
func (p point) lit() { p = point{1, 2, [2]int{}} }

// SA2003

var gmu sync.Mutex

type guarded struct {
	sync.RWMutex
	mu sync.Mutex
}

func deferLock() {
	gmu.Lock()
	defer gmu.Lock() // want SA2003
}

func deferParen(mu *sync.Mutex) {
	mu.Lock()
	defer (mu.Lock)() // want SA2003
}

func deferExpr(mu *sync.Mutex) {
	mu.Lock()
	defer (*sync.Mutex).Lock(mu) // want SA2003
}

func deferRLock(g *guarded) {
	g.RWMutex.RLock()
	defer g.RWMutex.RLock()
}

func deferLit(mu *sync.Mutex) {
	func() {
		mu.Lock()
		defer mu.Lock()
	}()
}

// SA4017

type code int

type two struct {
	a int
	b [2]int
}

func arr(n int) [3]int { return [3]int{n, n, n} }

func double(n int) int { return n * 2 }

func yes(n int) bool { return n > 1 }

func (c code) next() int { return int(c) + 1 }

func pair(n int) two { return two{n, [2]int{n, n}} }

func gdouble[T int | uint](n T) T { return n + n }

func pureStmtCall() {
	strings.ToUpper("a") // want SA4017
}

func pureStmtOwn() {
	double(1) // want SA4017
}

func pureStmtParen() {
	(double(2)) // want SA4017
}

func pureStmtMethod() {
	code(1).next() // want SA4017
}

func pureStmtGeneric() {
	gdouble(3)
}

func pureStmtChain() {
	time.Now().Add(1) // want SA4017
}

func pureStmtMethodExpr() {
	code.next(1) // want SA4017
}

func pureBlank() {
	_ = double(1)
}

func pureBlankVar() {
	var _ = double(2)
}

func pureBlankPair() {
	_, _ = double(1), 2
}

func pureBlankConverted() {
	_ = int64(double(1))
}

func pureBlankInterface() {
	_ = any(double(1))
}

func pureBlankNot() {
	_ = !yes(1)
}

func pureBlankAnd() {
	_ = yes(1) && yes(2)
}

func pureBlankOp() {
	_ = double(1) + 1
}

func pureOverwritten() int {
	x := double(1) // want SA4017
	x = 2
	return x
}

func pureResult() (n int) {
	n = double(1) // want SA4017
	return 3
}

func pureCopied() {
	x := double(1)
	y := x
	_ = y
}

func pureConstLen() {
	a := arr(1) // want SA4017
	println(len(a))
}

func pureConstRange() {
	a := arr(1) // want SA4017
	for i := range len(a) {
		println(i)
	}
}

func pureConstSizeof() {
	x := double(1) // want SA4017
	println(unsafe.Sizeof(x))
}

func pureConstArray() {
	a := arr(1) // want SA4017
	var b [len(a)]int
	println(b[0])
}

func pureDeadPanic() {
	x := double(1) // want SA4017
	panic("a")
	println(x)
}

func pureDeadReturn() {
	x := double(1) // want SA4017
	return
	println(x)
}

func pureDeadExit() {
	x := double(1) // want SA4017
	log.Fatal("a")
	println(x)
}

func pureDeadExpr(c *conn) {
	x := double(1) // want SA4017
	y := must(c)
	println(x, y)
}

func pureDeadArg(c *conn) {
	x := double(1) // want SA4017
	println(must(c), x)
}

func pureDeadBranch(c *conn, b bool) {
	x := double(1) // want SA4017
	if b {
		return
		println(x)
	}
	if must(c) > 1 {
		println(x)
	}
}

func pureDeadLoop(ch chan int) {
	x := double(1) // want SA4017
	for {
		<-ch
	}
	println(x)
}

func pureDeadLit() func() {
	return func() {
		x := double(1) // want SA4017
		panic("a")
		println(x)
	}
}

func pureDeadGeneric(b *box[int]) {
	x := double(1)
	b.fail()
	println(x)
}

func pureVarField() {
	x := pair(1)
	_ = x.a
}

func pureVarRange() {
	x := arr(1) // want SA4017
	for i := range x {
		println(i)
	}
}

func pureVarRangeField() {
	x := pair(1)
	for i := range x.b {
		println(i)
	}
}

func pureVarLenField() {
	x := pair(1) // want SA4017
	println(len(x.b))
}

func pureVarOffset() {
	x := pair(1) // want SA4017
	println(unsafe.Offsetof(x.b))
}

func pureVarPointer() {
	x := double(1)
	_ = &x
}

func pureVarClosure() {
	x := double(1)
	_ = func() int { return x }
}

func pureVarClosureDead() {
	x := double(1) // want SA4017
	return
	_ = func() int { return x }
}

func pureVarIfDead() {
	x := yes(1) // want SA4017
	if x {
	}
}

func pureVarSwitchDead() {
	x := double(1) // want SA4017
	switch x {
	}
}

func pureVarSelf() {
	x := double(1) // want SA4017
	x = x
}

func pureVarPairDead() {
	x, y := double(1), 2
	println(y)
	_ = x
}

func pureVarTypeSwitch() {
	x := any(double(1))
	switch x.(type) {
	}
}

func pureVarDeadParenPanic() {
	x := double(1) // want SA4017
	(panic)("a")
	println(x)
}

func pureVarDeadSelect() {
	x := double(1) // want SA4017
	select {}
	println(x)
}

func pureVarDeadGoto() {
	x := double(1) // want SA4017
	goto end
	println(x)
end:
}

func pureIf(a bool) {
	if yes(1) { // want SA4017
	}
}

func pureIfElse(a bool) {
	if yes(1) { // want SA4017
	} else {
	}
}

func pureIfAnd(a bool) {
	if yes(1) && a {
	}
}

func pureIfOr(a bool) {
	if a || yes(1) { // want SA4017
	}
}

func pureIfNot(a bool) {
	if !(yes(1)) { // want SA4017
	}
}

func pureIfSwitch(a bool) {
	if yes(1) { // want SA4017
		switch {
		}
	}
}

func pureIfSwitchCase(a bool) {
	if yes(1) { // want SA4017
		switch {
		default:
		}
	}
}

func pureIfConst(a bool) {
	if yes(1) { // want SA4017
		const c = 1
	}
}

func pureIfVar(a bool) {
	if yes(1) { // want SA4017
		var _ int
	}
}

func pureIfBlock(a bool) {
	if yes(1) { // want SA4017
		{
		}
	}
}

func pureIfBlank(a bool) {
	if yes(1) {
		_ = 1
	}
}

func pureIfIf(a bool) {
	if yes(1) { // want SA4017
		if true {
		}
	}
}

func pureIfFor(a bool) {
	if yes(1) {
		for false {
		}
	}
}

func pureIfForInit(a bool) {
	if yes(1) {
		for false {
			println(1)
		}
	}
}

func pureIfLabel(a bool) {
	if yes(1) { // want SA4017
	l:
		for {
			break l
		}
	}
}

func pureIfBreak(a bool) {
	if yes(1) { // want SA4017
		for {
			break
		}
	}
}

func pureIfGoto(a bool) {
	if yes(1) { // want SA4017
		goto end
	}
end:
}

func pureIfReturn(a bool) {
	if yes(1) {
		return
	}
}

func pureIfReturnElse(a bool) {
	if yes(1) {
		return
	} else {
		return
	}
}

func pureCase(a bool) {
	switch {
	case yes(1): // want SA4017
	}
}

func pureCaseFirst(a bool) {
	switch {
	case yes(1):
	case a:
		println(1)
	}
}

func pureCaseFall(a bool) {
	switch {
	case yes(1):
		fallthrough
	case a:
		println(1)
	}
}

func pureCaseFallAll(a bool) {
	switch {
	case yes(1): // want SA4017
		fallthrough
	default:
		println(1)
	}
}

func pureCaseTrue(a bool) {
	switch true {
	case yes(1): // want SA4017
	}
}

func pureTag(a bool) {
	switch yes(1) { // want SA4017
	}
}

func pureTagDefault(a bool) {
	switch double(1) { // want SA4017
	default:
	}
}

func pureTagCase(a bool) {
	switch double(1) {
	case 1:
	}
}

func pureTagInit(a bool) {
	switch x := double(1); x { // want SA4017
	}
}

func pureFor(a bool) {
	for yes(1) {
	}
}

func pureForPost(a bool) {
	for i := 0; yes(i); i++ {
	}
}

func pureForContinue(a bool) {
	for i := 0; i < 3; i++ {
		if yes(i) { // want SA4017
			continue
		}
	}
}

func pureForBreak(a bool) {
	for yes(1) { // want SA4017
		break
	}
}

func pureRangeArray(a bool) {
	for range arr(1) { // want SA4017
	}
}

func pureRangeKey(a bool) {
	for i := range arr(1) { // want SA4017
		println(i)
	}
}

func pureRangeInt(a bool) {
	for range double(1) {
	}
}

func pureIfPanic(a bool) {
	if yes(1) {
		select {}
	}
}

func pureValue() {
	f := strings.ToUpper
	f("a") // want SA4017
}

func pureValueVar() {
	f := strings.ToUpper
	x := f("b") // want SA4017
	x = "c"
	println(x)
}

func pureValueMethod() {
	f := code.next
	f(1) // want SA4017
}

func pureLit() {
	func() int { return 1 }()
}

func pureLitIn() {
	func() {
		double(1) // want SA4017
	}()
}

func pureConverted() {
	x := int64(double(1))
	x = 2
	println(x)
}

func pureDefer() {
	defer double(1)
	go double(2)
}

func spin(n int) int {
	for {
		n++
	}
}

func pureHang(c *conn) {
	c.n = spin(1) // want SA4017
}
