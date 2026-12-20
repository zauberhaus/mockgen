// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.
// cspell:words targs

package loader

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"unicode"

	"golang.org/x/tools/go/packages"
)

// resolver evaluates type expressions in specs against the loaded package.
type resolver struct {
	pkg     *types.Package
	imports map[string]string           // package name -> import path (from Config.Imports)
	byName  map[string][]*types.Package // package name -> all reachable packages with that name
	ctx     *types.Context
}

func newResolver(pkg *packages.Package, imports map[string]string) *resolver {
	r := &resolver{pkg: pkg.Types, imports: imports, byName: map[string][]*types.Package{}, ctx: types.NewContext()}
	seen := map[*types.Package]bool{}
	var walk func(p *types.Package)
	walk = func(p *types.Package) {
		if seen[p] {
			return
		}
		seen[p] = true
		r.byName[p.Name()] = append(r.byName[p.Name()], p)
		for _, imp := range p.Imports() {
			walk(imp)
		}
	}
	walk(pkg.Types)
	return r
}

// spec parses a spec that is not a plain identifier. The spec is valid Go
// alias syntax once prefixed with "type ", so the Go parser does the work:
//
//	Repo[int]                        -> type _ = Repo[int]
//	IntRepo=Repo[int]                -> type IntRepo = Repo[int]
//	StringCache[V any]=Cache[string,V] -> type StringCache[V any] = Cache[string,V]
func (r *resolver) spec(spec string) (*Interface, error) {
	lhs, rhs, named := strings.Cut(spec, "=")
	if !named {
		lhs, rhs = "_", spec
	}
	src := "package p\ntype " + strings.TrimSpace(lhs) + " = " + strings.TrimSpace(rhs) + "\n"
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("invalid spec: %w", err)
	}
	ts := f.Decls[0].(*ast.GenDecl).Specs[0].(*ast.TypeSpec)

	scope := types.NewScope(nil, token.NoPos, token.NoPos, "spec")
	params, err := r.typeParams(ts.TypeParams, scope)
	if err != nil {
		return nil, err
	}
	t, err := r.typ(ts.Type, scope)
	if err != nil {
		return nil, err
	}

	source := strings.TrimSpace(rhs)
	name := ts.Name.Name
	if name == "_" {
		name = deriveName(t, source)
	}
	return newInterface(name, source, t, params)
}

// typeParams declares the type parameters of a spec's left-hand side.
func (r *resolver) typeParams(fl *ast.FieldList, scope *types.Scope) ([]*types.TypeParam, error) {
	if fl == nil {
		return nil, nil
	}
	var (
		params []*types.TypeParam
		bounds []ast.Expr
	)
	for _, field := range fl.List {
		for _, n := range field.Names {
			tn := types.NewTypeName(token.NoPos, r.pkg, n.Name, nil)
			tp := types.NewTypeParam(tn, nil)
			if scope.Insert(tn) != nil {
				return nil, fmt.Errorf("type parameter %s redeclared", n.Name)
			}
			params = append(params, tp)
			bounds = append(bounds, field.Type)
		}
	}
	// Constraints may refer to any of the parameters, so set them afterwards.
	for i, tp := range params {
		c, err := r.constraint(bounds[i], scope)
		if err != nil {
			return nil, fmt.Errorf("constraint of %s: %w", tp.Obj().Name(), err)
		}
		tp.SetConstraint(c)
	}
	// Bind the parameters so that they behave like declared ones.
	types.NewSignatureType(nil, nil, params, nil, nil, false)
	return params, nil
}

// constraint evaluates a type-parameter constraint. Non-interface
// constraints (such as ~int | string, or *T) become implicit interfaces, as
// they do in Go source.
func (r *resolver) constraint(e ast.Expr, scope *types.Scope) (types.Type, error) {
	var terms []*types.Term
	var collect func(e ast.Expr) error
	collect = func(e ast.Expr) error {
		switch e := e.(type) {
		case *ast.BinaryExpr:
			if e.Op != token.OR {
				return fmt.Errorf("unexpected operator %s in constraint", e.Op)
			}
			if err := collect(e.X); err != nil {
				return err
			}
			return collect(e.Y)
		case *ast.UnaryExpr:
			if e.Op != token.TILDE {
				return fmt.Errorf("unexpected operator %s in constraint", e.Op)
			}
			t, err := r.typ(e.X, scope)
			if err != nil {
				return err
			}
			terms = append(terms, types.NewTerm(true, t))
			return nil
		default:
			t, err := r.typ(e, scope)
			if err != nil {
				return err
			}
			terms = append(terms, types.NewTerm(false, t))
			return nil
		}
	}
	if err := collect(e); err != nil {
		return nil, err
	}
	if len(terms) == 1 && !terms[0].Tilde() {
		if _, ok := terms[0].Type().Underlying().(*types.Interface); ok {
			return terms[0].Type(), nil
		}
	}
	var embedded types.Type = types.NewUnion(terms)
	if len(terms) == 1 && !terms[0].Tilde() {
		embedded = terms[0].Type()
	}
	iface := types.NewInterfaceType(nil, []types.Type{embedded})
	iface.MarkImplicit()
	return iface, nil
}

// typ evaluates a type expression.
func (r *resolver) typ(e ast.Expr, scope *types.Scope) (types.Type, error) {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return r.typ(e.X, scope)
	case *ast.Ident, *ast.SelectorExpr:
		tn, err := r.typeName(e, scope)
		if err != nil {
			return nil, err
		}
		if isGeneric(tn.Type()) {
			return nil, fmt.Errorf("generic type %s used without instantiation", tn.Name())
		}
		return tn.Type(), nil
	case *ast.IndexExpr:
		return r.instantiate(e.X, []ast.Expr{e.Index}, scope)
	case *ast.IndexListExpr:
		return r.instantiate(e.X, e.Indices, scope)
	case *ast.StarExpr:
		t, err := r.typ(e.X, scope)
		if err != nil {
			return nil, err
		}
		return types.NewPointer(t), nil
	case *ast.ArrayType:
		elem, err := r.typ(e.Elt, scope)
		if err != nil {
			return nil, err
		}
		if e.Len == nil {
			return types.NewSlice(elem), nil
		}
		lit, ok := e.Len.(*ast.BasicLit)
		if !ok || lit.Kind != token.INT {
			return nil, fmt.Errorf("array length must be an integer literal")
		}
		n, ok := constant.Int64Val(constant.MakeFromLiteral(lit.Value, lit.Kind, 0))
		if !ok {
			return nil, fmt.Errorf("invalid array length %s", lit.Value)
		}
		return types.NewArray(elem, n), nil
	case *ast.MapType:
		k, err := r.typ(e.Key, scope)
		if err != nil {
			return nil, err
		}
		v, err := r.typ(e.Value, scope)
		if err != nil {
			return nil, err
		}
		return types.NewMap(k, v), nil
	case *ast.ChanType:
		elem, err := r.typ(e.Value, scope)
		if err != nil {
			return nil, err
		}
		dir := types.SendRecv
		switch e.Dir {
		case ast.SEND:
			dir = types.SendOnly
		case ast.RECV:
			dir = types.RecvOnly
		}
		return types.NewChan(dir, elem), nil
	case *ast.FuncType:
		params, variadic, err := r.tuple(e.Params, scope, true)
		if err != nil {
			return nil, err
		}
		results, _, err := r.tuple(e.Results, scope, false)
		if err != nil {
			return nil, err
		}
		return types.NewSignatureType(nil, nil, nil, params, results, variadic), nil
	case *ast.InterfaceType:
		return r.interfaceType(e, scope)
	case *ast.StructType:
		if e.Fields == nil || len(e.Fields.List) == 0 {
			return types.NewStruct(nil, nil), nil
		}
	}
	return nil, fmt.Errorf("unsupported type expression %T in spec; declare a named type in the package instead", e)
}

// interfaceType evaluates an interface literal, such as the constraint
// interface{ *T; Reset() }.
func (r *resolver) interfaceType(e *ast.InterfaceType, scope *types.Scope) (types.Type, error) {
	var (
		methods  []*types.Func
		embedded []types.Type
	)
	if e.Methods != nil {
		for _, field := range e.Methods.List {
			if len(field.Names) == 0 {
				c, err := r.constraint(field.Type, scope)
				if err != nil {
					return nil, err
				}
				// An implicit interface wraps a type set term; embed the term.
				if ci, ok := c.(*types.Interface); ok && ci.IsImplicit() {
					c = ci.EmbeddedType(0)
				}
				embedded = append(embedded, c)
				continue
			}
			ft, ok := field.Type.(*ast.FuncType)
			if !ok {
				return nil, fmt.Errorf("invalid interface method")
			}
			sig, err := r.typ(ft, scope)
			if err != nil {
				return nil, err
			}
			for _, n := range field.Names {
				methods = append(methods, types.NewFunc(token.NoPos, r.pkg, n.Name, sig.(*types.Signature)))
			}
		}
	}
	return types.NewInterfaceType(methods, embedded), nil
}

func (r *resolver) tuple(fl *ast.FieldList, scope *types.Scope, params bool) (*types.Tuple, bool, error) {
	if fl == nil {
		return nil, false, nil
	}
	var (
		vars     []*types.Var
		variadic bool
	)
	for i, field := range fl.List {
		te := field.Type
		if ell, ok := te.(*ast.Ellipsis); ok {
			if !params || i != len(fl.List)-1 {
				return nil, false, fmt.Errorf("misplaced ...")
			}
			variadic = true
			te = &ast.ArrayType{Elt: ell.Elt}
		}
		t, err := r.typ(te, scope)
		if err != nil {
			return nil, false, err
		}
		names := field.Names
		if len(names) == 0 {
			names = []*ast.Ident{{Name: ""}}
		}
		for _, n := range names {
			vars = append(vars, types.NewParam(token.NoPos, r.pkg, n.Name, t))
		}
	}
	return types.NewTuple(vars...), variadic, nil
}

func (r *resolver) instantiate(base ast.Expr, args []ast.Expr, scope *types.Scope) (types.Type, error) {
	tn, err := r.typeName(base, scope)
	if err != nil {
		return nil, err
	}
	if !isGeneric(tn.Type()) {
		return nil, fmt.Errorf("%s is not a generic type", tn.Name())
	}
	targs := make([]types.Type, len(args))
	for i, a := range args {
		if targs[i], err = r.typ(a, scope); err != nil {
			return nil, err
		}
	}
	t, err := types.Instantiate(r.ctx, tn.Type(), targs, true)
	if err != nil {
		return nil, fmt.Errorf("instantiate %s: %w", tn.Name(), err)
	}
	return t, nil
}

func isGeneric(t types.Type) bool {
	switch t := t.(type) {
	case *types.Named:
		return t.TypeParams().Len() > 0 && t.TypeArgs().Len() == 0
	case *types.Alias:
		return t.TypeParams().Len() > 0 && t.TypeArgs().Len() == 0
	}
	return false
}

// typeName resolves an identifier or a qualified identifier to a type name.
// Identifiers are looked up in the spec's type parameters, the loaded
// package and the universe; qualifiers name a package the loaded package
// depends on, or one given in Config.Imports.
func (r *resolver) typeName(e ast.Expr, scope *types.Scope) (*types.TypeName, error) {
	var obj types.Object
	switch e := e.(type) {
	case *ast.Ident:
		if obj = scope.Lookup(e.Name); obj == nil {
			if obj = r.pkg.Scope().Lookup(e.Name); obj == nil {
				obj = types.Universe.Lookup(e.Name)
			}
		}
		if obj == nil {
			return nil, fmt.Errorf("undefined: %s", e.Name)
		}
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		if !ok {
			return nil, fmt.Errorf("invalid qualified identifier")
		}
		p, err := r.lookupPackage(x.Name)
		if err != nil {
			return nil, err
		}
		if obj = p.Scope().Lookup(e.Sel.Name); obj == nil || !obj.Exported() {
			return nil, fmt.Errorf("undefined: %s.%s", x.Name, e.Sel.Name)
		}
	default:
		return nil, fmt.Errorf("expected a type name, got %T", e)
	}
	tn, ok := obj.(*types.TypeName)
	if !ok {
		return nil, fmt.Errorf("%s is not a type", obj.Name())
	}
	return tn, nil
}

func (r *resolver) lookupPackage(name string) (*types.Package, error) {
	if path, ok := r.imports[name]; ok {
		for _, ps := range r.byName {
			for _, p := range ps {
				if p.Path() == path {
					return p, nil
				}
			}
		}
		return nil, fmt.Errorf("package %s (%s) is not a dependency of %s", name, path, r.pkg.Path())
	}
	switch ps := r.byName[name]; len(ps) {
	case 0:
		return nil, fmt.Errorf("unknown package %s: it must be a dependency of %s, or be given with -imports %s=<path>", name, r.pkg.Path(), name)
	case 1:
		return ps[0], nil
	default:
		paths := make([]string, len(ps))
		for i, p := range ps {
			paths[i] = p.Path()
		}
		return nil, fmt.Errorf("package name %s is ambiguous (%s); disambiguate with -imports %s=<path>", name, strings.Join(paths, ", "), name)
	}
}

// deriveName makes a mock-name stem from an instantiation, e.g.
// Repo[*other.Pair[string, int]] -> RepoOtherPairStringInt.
func deriveName(t types.Type, source string) string {
	var b strings.Builder
	if n, ok := t.(interface{ Obj() *types.TypeName }); ok {
		b.WriteString(n.Obj().Name())
		if a, ok := t.(interface{ TypeArgs() *types.TypeList }); ok && a.TypeArgs() != nil {
			for i := range a.TypeArgs().Len() {
				s := types.TypeString(a.TypeArgs().At(i), func(p *types.Package) string { return p.Name() })
				b.WriteString(camel(s))
			}
		}
		return b.String()
	}
	return camel(source)
}

func camel(s string) string {
	var b strings.Builder
	upper := true
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			upper = true
			continue
		}
		if upper {
			r = unicode.ToUpper(r)
			upper = false
		}
		b.WriteRune(r)
	}
	return b.String()
}
