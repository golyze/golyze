// Package sa1027 is a copy of honnef.co/go/tools/staticcheck/sa1027 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1027

import (
	"fmt"
	"go/types"

	upstream "honnef.co/go/tools/staticcheck/sa1027"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/callcheck"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/ir/irutil"
)

func init() { callcheck.Install(upstream.Analyzer, checkAtomicAlignment) }

var checkAtomicAlignment = map[string]callcheck.Check{
	"sync/atomic.AddInt64":             checkAtomicAlignmentImpl,
	"sync/atomic.AddUint64":            checkAtomicAlignmentImpl,
	"sync/atomic.CompareAndSwapInt64":  checkAtomicAlignmentImpl,
	"sync/atomic.CompareAndSwapUint64": checkAtomicAlignmentImpl,
	"sync/atomic.LoadInt64":            checkAtomicAlignmentImpl,
	"sync/atomic.LoadUint64":           checkAtomicAlignmentImpl,
	"sync/atomic.StoreInt64":           checkAtomicAlignmentImpl,
	"sync/atomic.StoreUint64":          checkAtomicAlignmentImpl,
	"sync/atomic.SwapInt64":            checkAtomicAlignmentImpl,
	"sync/atomic.SwapUint64":           checkAtomicAlignmentImpl,
}

func checkAtomicAlignmentImpl(call *callcheck.Call) {
	sizes := call.Pass.TypesSizes
	if sizes.Sizeof(types.Typ[types.Uintptr]) != 4 {
		// Not running on a 32-bit platform
		return
	}
	v, ok := irutil.Flatten(call.Args[0].Value.Value).(*ir.FieldAddr)
	if !ok {
		// TODO(dh): also check indexing into arrays and slices
		return
	}
	T := v.X.Type().Underlying().(*types.Pointer).Elem().Underlying().(*types.Struct)
	fields := make([]*types.Var, 0, T.NumFields())
	for i := 0; i < T.NumFields() && i <= v.Field; i++ {
		fields = append(fields, T.Field(i))
	}

	off := sizes.Offsetsof(fields)[v.Field]
	if off%8 != 0 {
		msg := fmt.Sprintf("address of non 64-bit aligned field %s passed to %s",
			T.Field(v.Field).Name(),
			irutil.CallName(call.Instr.Common()))
		call.Invalid(msg)
	}
}
