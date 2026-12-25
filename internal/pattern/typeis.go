package pattern

import (
	"go/scanner"
	"go/token"
	"go/types"
	"strings"
)

// typeIs compares a type with a type written by package path or by package
// name: net/http.Header and http.Header both name http.Header. byte, rune and
// any are the types they stand for, and a type written with another alias is
// also the type behind it.
func typeIs(t types.Type, want string) bool {
	want = spelling(want)
	// The type as written comes first, for a condition that names an alias.
	return named(t, want) || named(unalias(t), want)
}

func named(t types.Type, want string) bool {
	return spelling(types.TypeString(t, (*types.Package).Path)) == want ||
		spelling(types.TypeString(t, (*types.Package).Name)) == want
}

// spelling writes a type expression one way: its tokens apart, with uint8 for
// byte, int32 for rune and interface{} for any. It works on tokens because a
// type with package paths, as in []net/http.Cookie, is not a Go expression.
func spelling(s string) string {
	fset := token.NewFileSet()
	var sc scanner.Scanner
	// types.TypeString marks a type parameter with the name of a predeclared
	// type by a comment alone, so comments are part of the spelling.
	sc.Init(fset.AddFile("", -1, len(s)), []byte(s), nil, scanner.ScanComments)
	var out []string
	prev := token.ILLEGAL
	for {
		_, tok, lit := sc.Scan()
		switch {
		case tok == token.EOF:
			return strings.Join(out, " ")
		case tok == token.SEMICOLON && lit == "\n":
			continue
		case tok == token.IDENT && prev != token.PERIOD && lit == "byte":
			lit = "uint8"
		case tok == token.IDENT && prev != token.PERIOD && lit == "rune":
			lit = "int32"
		case tok == token.IDENT && prev != token.PERIOD && lit == "any":
			lit = "interface { }"
		case lit == "":
			lit = tok.String()
		}
		out = append(out, lit)
		prev = tok
	}
}

// unalias rebuilds t without the aliases inside it, which types.TypeString
// prints by their own names. It does not look into named types, only into
// their type arguments, so it ends on recursive types.
func unalias(t types.Type) types.Type {
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		return types.Typ[t.Kind()]
	case *types.Pointer:
		return types.NewPointer(unalias(t.Elem()))
	case *types.Slice:
		return types.NewSlice(unalias(t.Elem()))
	case *types.Array:
		return types.NewArray(unalias(t.Elem()), t.Len())
	case *types.Map:
		return types.NewMap(unalias(t.Key()), unalias(t.Elem()))
	case *types.Chan:
		return types.NewChan(t.Dir(), unalias(t.Elem()))
	case *types.Tuple:
		return unaliasTuple(t)
	case *types.Signature:
		// A generic signature owns its type parameters, which no other can take.
		if t.TypeParams() != nil {
			return t
		}
		return types.NewSignatureType(nil, nil, nil, unaliasTuple(t.Params()), unaliasTuple(t.Results()), t.Variadic())
	case *types.Struct:
		fields := make([]*types.Var, t.NumFields())
		tags := make([]string, t.NumFields())
		for i := range fields {
			f := t.Field(i)
			typ := f.Type()
			// An embedded alias names its field, which the printed type
			// shows by the field's type only.
			if !f.Embedded() {
				typ = unalias(typ)
			}
			fields[i] = types.NewField(f.Pos(), f.Pkg(), f.Name(), typ, f.Embedded())
			tags[i] = t.Tag(i)
		}
		return types.NewStruct(fields, tags)
	case *types.Interface:
		methods := make([]*types.Func, t.NumExplicitMethods())
		for i := range methods {
			m := t.ExplicitMethod(i)
			sig := m.Type().(*types.Signature)
			methods[i] = types.NewFunc(m.Pos(), m.Pkg(), m.Name(), types.NewSignatureType(nil, nil, nil, unaliasTuple(sig.Params()), unaliasTuple(sig.Results()), sig.Variadic()))
		}
		embedded := make([]types.Type, t.NumEmbeddeds())
		for i := range embedded {
			embedded[i] = unalias(t.EmbeddedType(i))
		}
		return types.NewInterfaceType(methods, embedded).Complete()
	case *types.Named:
		if t.TypeArgs() == nil {
			return t
		}
		args := make([]types.Type, t.TypeArgs().Len())
		for i := range args {
			args[i] = unalias(t.TypeArgs().At(i))
		}
		inst, err := types.Instantiate(nil, t.Origin(), args, false)
		if err != nil {
			return t
		}
		return inst
	default:
		return t
	}
}

func unaliasTuple(t *types.Tuple) *types.Tuple {
	if t == nil {
		return nil
	}
	vars := make([]*types.Var, t.Len())
	for i := range vars {
		v := t.At(i)
		vars[i] = types.NewParam(v.Pos(), v.Pkg(), v.Name(), unalias(v.Type()))
	}
	return types.NewTuple(vars...)
}
