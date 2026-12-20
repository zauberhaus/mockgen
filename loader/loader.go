// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.

// Package loader turns Go interfaces into a model the generator can render.
//
// Unlike mockgen's own model, the loader keeps go/types values, so every type
// Go can express (unions, ~T terms, pointer-method constraints, struct and
// interface literals, generic aliases, instantiated generics) can be rendered
// without loss.
package loader

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

// Package is the set of interfaces to mock from one source package.
type Package struct {
	Name       string // package name of the source package
	PkgPath    string // import path of the source package
	Interfaces []*Interface

	types *types.Package
}

// Types returns the go/types package the interfaces were loaded from.
func (p *Package) Types() *types.Package { return p.types }

// Interface is one interface to mock.
type Interface struct {
	// Name keys -mock_names and gives the default mock name ("Mock"+Name).
	Name string
	// Source is how the interface was spelled, e.g. "Repo" or "Repo[int]".
	Source string
	// TypeParams of the mock. Empty for non-generic and fully instantiated
	// interfaces.
	TypeParams []*types.TypeParam
	// Methods sorted by name, with type arguments substituted.
	Methods []*Method
}

// Method is one method of an interface.
type Method struct {
	Name string
	Sig  *types.Signature
}

// Config controls loading.
type Config struct {
	// BuildFlags are passed to the go command.
	BuildFlags []string
	// Dir is the directory the go command runs in; empty means the current one.
	Dir string
	// Imports maps package names to import paths, for qualified identifiers
	// in specs such as "Repo[model.User]".
	Imports map[string]string
	// Exclude names interfaces to skip when all interfaces are selected.
	Exclude map[string]bool
}

// LoadPackage loads the package at pattern (an import path or a relative
// directory such as ".") and the interfaces named by specs.
//
// A spec is one of:
//
//	Repo                          an interface, generic or not
//	Repo[int]                     an instantiation; mock is MockRepoInt
//	IntRepo=Repo[int]             an instantiation with an explicit name
//	StringCache[V any]=Cache[string, V]
//	                              a partial instantiation; the mock stays
//	                              generic in V
//
// With no specs, every interface declared in the package is mocked, except
// constraint interfaces and those in cfg.Exclude.
func LoadPackage(cfg Config, pattern string, specs []string) (*Package, error) {
	pkg, err := load(cfg, false, pattern)
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		return fromDecls(cfg, pkg, nil)
	}
	return fromSpecs(cfg, pkg, specs)
}

// LoadFile loads the package containing the Go source file and mocks every
// interface declared in that file, like mockgen's source mode.
func LoadFile(cfg Config, file string) (*Package, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	pkg, err := load(cfg, strings.HasSuffix(abs, "_test.go"), "file="+abs)
	if err != nil {
		return nil, err
	}
	for _, f := range pkg.Syntax {
		if sameFile(pkg.Fset.File(f.Pos()).Name(), abs) {
			return fromDecls(cfg, pkg, f)
		}
	}
	return nil, fmt.Errorf("file %s not found in package %s", file, pkg.PkgPath)
}

func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

func load(cfg Config, tests bool, pattern string) (*packages.Package, error) {
	pCfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedImports | packages.NeedDeps |
			packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo,
		BuildFlags: cfg.BuildFlags,
		Dir:        cfg.Dir,
		Tests:      tests,
	}
	pkgs, err := packages.Load(pCfg, pattern)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", pattern, err)
	}
	if tests {
		// Prefer the test variant ("p [p.test]" or "p_test [p.test]").
		pkgs = filterTestVariants(pkgs)
	}
	if len(pkgs) != 1 {
		return nil, fmt.Errorf("load %s: expected 1 package, got %d", pattern, len(pkgs))
	}
	pkg := pkgs[0]
	if len(pkg.Errors) > 0 {
		errs := make([]error, len(pkg.Errors))
		for i, e := range pkg.Errors {
			errs[i] = e
		}
		err := errors.Join(errs...)
		if strings.Contains(err.Error(), "build constraints exclude all Go files") {
			err = fmt.Errorf("%w (%s)", err, cgoHint)
		}
		return nil, fmt.Errorf("load %s: %w", pattern, err)
	}
	return pkg, nil
}

func filterTestVariants(pkgs []*packages.Package) []*packages.Package {
	var out []*packages.Package
	for _, p := range pkgs {
		if strings.HasSuffix(p.ID, ".test]") {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return pkgs
	}
	return out
}

func newPackage(pkg *packages.Package) *Package {
	return &Package{Name: pkg.Types.Name(), PkgPath: pkg.PkgPath, types: pkg.Types}
}

// fromDecls mocks every interface declared in file, or in the whole package
// when file is nil.
func fromDecls(cfg Config, pkg *packages.Package, file *ast.File) (*Package, error) {
	out := newPackage(pkg)
	files := pkg.Syntax
	if file != nil {
		files = []*ast.File{file}
	}
	for _, f := range files {
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				name := spec.(*ast.TypeSpec).Name.Name
				if cfg.Exclude[name] {
					continue
				}
				obj := pkg.Types.Scope().Lookup(name)
				if obj == nil {
					continue
				}
				if _, ok := types.Unalias(obj.Type()).Underlying().(*types.Interface); !ok {
					continue
				}
				iface, err := declared(obj)
				if errors.Is(err, errConstraint) {
					continue // constraints can't be mocked; skip silently
				}
				if err != nil {
					return nil, err
				}
				out.Interfaces = append(out.Interfaces, iface)
			}
		}
	}
	return out, nil
}

func fromSpecs(cfg Config, pkg *packages.Package, specs []string) (*Package, error) {
	out := newPackage(pkg)
	r := newResolver(pkg, cfg.Imports)
	for _, spec := range specs {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		var (
			iface *Interface
			err   error
		)
		if token.IsIdentifier(spec) {
			obj := pkg.Types.Scope().Lookup(spec)
			if obj == nil {
				if len(pkg.Syntax) == 0 {
					return nil, fmt.Errorf("interface %s does not exist in %s: no Go files match this build (%s)", spec, pkg.PkgPath, cgoHint)
				}
				return nil, fmt.Errorf("interface %s does not exist in %s", spec, pkg.PkgPath)
			}
			iface, err = declared(obj)
		} else {
			iface, err = r.spec(spec)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", spec, err)
		}
		out.Interfaces = append(out.Interfaces, iface)
	}
	return out, nil
}

const cgoHint = "if the package uses cgo, check that CGO_ENABLED=1 and a C compiler is installed"

var errConstraint = errors.New("is a constraint interface and cannot be mocked")

// declared builds the mock model of a package-level interface declaration.
// The mock takes the type parameters of the declaration itself: those of a
// generic interface or a generic alias, and none for an alias or a defined
// type that names an instantiation.
func declared(obj types.Object) (*Interface, error) {
	tn, ok := obj.(*types.TypeName)
	if !ok {
		return nil, fmt.Errorf("%s is not a type", obj.Name())
	}
	var params *types.TypeParamList
	switch t := tn.Type().(type) {
	case *types.Alias:
		params = t.TypeParams()
	case *types.Named:
		if t.Origin() == t {
			params = t.TypeParams()
		}
	}
	return newInterface(obj.Name(), obj.Name(), tn.Type(), list(params))
}

func list(l *types.TypeParamList) []*types.TypeParam {
	if l == nil {
		return nil
	}
	out := make([]*types.TypeParam, l.Len())
	for i := range out {
		out[i] = l.At(i)
	}
	return out
}

func newInterface(name, source string, t types.Type, params []*types.TypeParam) (*Interface, error) {
	iface, ok := types.Unalias(t).Underlying().(*types.Interface)
	if !ok {
		return nil, fmt.Errorf("%s is not an interface, it is %s", source, types.Unalias(t).Underlying())
	}
	if !iface.IsMethodSet() {
		return nil, fmt.Errorf("%s %w", source, errConstraint)
	}
	iface2 := &Interface{Name: name, Source: source, TypeParams: params}
	for m := range iface.Methods() {
		iface2.Methods = append(iface2.Methods, &Method{Name: m.Name(), Sig: m.Type().(*types.Signature)})
	}
	sort.Slice(iface2.Methods, func(i, j int) bool { return iface2.Methods[i].Name < iface2.Methods[j].Name })
	return iface2, nil
}
