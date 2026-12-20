// Copyright 2026 Zauberhaus
// Licensed to Zauberhaus under one or more agreements.
// Zauberhaus licenses this file to you under the Apache 2.0 License.
// See the LICENSE file in the project root for more information.
// cspell:words godoc modfile
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/build"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/zauberhaus/mockgen/generator"
	"github.com/zauberhaus/mockgen/loader"
)

// options holds the command-line flags.
type options struct {
	source, destination, mockNames, packageOut, selfPackage    string
	copyrightFile, buildConstraint, imports, excludeInterfaces string
	buildFlags                                                 string
	writeCmdComment, writePkgComment, writeSourceComment       bool
	writeGenerateDirective, typed, debugParser, showVersion    bool
}

func newFlagSet(o *options, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("mockgen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.source, "source", "", "(source mode) Input Go source file; enables source mode.")
	fs.StringVar(&o.destination, "destination", "", "Output file; defaults to stdout.")
	fs.StringVar(&o.mockNames, "mock_names", "", "Comma-separated interfaceName=mockName pairs of explicit mock names to use. Mock names default to 'Mock'+ interfaceName suffix.")
	fs.StringVar(&o.packageOut, "package", "", "Package of the generated code; defaults to the package of the input with a 'mock_' prefix.")
	fs.StringVar(&o.selfPackage, "self_package", "", "The full package import path for the generated code. Prevents import cycles when the mock is generated into one of its input packages.")
	fs.BoolVar(&o.writeCmdComment, "write_command_comment", true, "Writes the command used as a comment if true.")
	fs.BoolVar(&o.writePkgComment, "write_package_comment", true, "Writes package documentation comment (godoc) if true.")
	fs.BoolVar(&o.writeSourceComment, "write_source_comment", true, "Writes original file (source mode) or interface names (package mode) comment if true.")
	fs.BoolVar(&o.writeGenerateDirective, "write_generate_directive", false, "Add //go:generate directive to regenerate the mock")
	fs.StringVar(&o.copyrightFile, "copyright_file", "", "Copyright file used to add copyright header")
	fs.StringVar(&o.buildConstraint, "build_constraint", "", "If non-empty, added as //go:build <constraint>")
	fs.BoolVar(&o.typed, "typed", false, "Generate Type-safe 'Return', 'Do', 'DoAndReturn' function")
	fs.StringVar(&o.imports, "imports", "", "Comma-separated name=path pairs: import names for the generated code, and packages that qualified names in interface specs refer to.")
	fs.StringVar(&o.excludeInterfaces, "exclude_interfaces", "", "Comma-separated names of interfaces to be excluded (source mode, or package mode without an interface list)")
	fs.StringVar(&o.buildFlags, "build_flags", "", "(package mode) Additional flags for go build.")
	fs.BoolVar(&o.debugParser, "debug_parser", false, "Print out parser results only.")
	fs.BoolVar(&o.showVersion, "version", false, "Print version.")
	fs.Usage = func() {
		_, _ = io.WriteString(stderr, usageText)
		fs.PrintDefaults()
	}
	return fs
}

const usageText = `mockgen generates gomock mocks, with full support for generics.

Package mode takes an import path (or "." for the current directory) and an
optional comma-separated list of interface specs. Without a list, every
interface in the package is mocked.

	mockgen database/sql/driver Conn,Driver
	mockgen . SomeInterface

An interface spec is one of:

	Repo                               a generic or non-generic interface
	Repo[int]                          an instantiation (mock: MockRepoInt)
	IntRepo=Repo[int]                  an instantiation with a name (mock: MockIntRepo)
	StringCache[V any]=Cache[string,V] a partial instantiation, still generic in V

Type arguments may name types of any package the input depends on, such as
Repo[model.User]; use -imports to add or disambiguate packages.

Source mode mocks every interface declared in one file:

	mockgen -source=foo.go [other options]

`

func main() {
	err := run(os.Args, os.Stdout, os.Stderr)
	switch {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
		// -h or -help: usage has been printed.
	default:
		fmt.Fprintln(os.Stderr, "mockgen:", err)
		os.Exit(1)
	}
}

// run is the command: args[0] is the program name, the rest are its
// arguments. Mocks go to stdout unless -destination is given; usage and
// warnings go to stderr.
func run(args []string, stdout, stderr io.Writer) error {
	var o options
	fs := newFlagSet(&o, stderr)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	if o.showVersion {
		printVersion(stdout)
		return nil
	}

	cfg := loader.Config{Exclude: map[string]bool{}}
	var err error
	if cfg.Imports, err = parsePairs(o.imports, "imports"); err != nil {
		return err
	}
	mockNames, err := parsePairs(o.mockNames, "mock names")
	if err != nil {
		return err
	}
	cfg.BuildFlags = strings.Fields(o.buildFlags)
	for name := range strings.SplitSeq(o.excludeInterfaces, ",") {
		if name = strings.TrimSpace(name); name != "" {
			cfg.Exclude[name] = true
		}
	}

	var (
		pkg           *loader.Package
		srcInterfaces string
	)
	if o.source != "" {
		pkg, err = loader.LoadFile(cfg, o.source)
	} else {
		if fs.NArg() < 1 || fs.NArg() > 2 {
			fs.Usage()
			return errors.New("expected an import path and an optional list of interfaces")
		}
		srcInterfaces = fs.Arg(1)
		pkg, err = loader.LoadPackage(cfg, fs.Arg(0), SplitSpecs(srcInterfaces))
	}
	if err != nil {
		return fmt.Errorf("loading input failed: %w", err)
	}
	if srcInterfaces == "" {
		names := make([]string, len(pkg.Interfaces))
		for i, iface := range pkg.Interfaces {
			names[i] = iface.Name
		}
		srcInterfaces = strings.Join(names, ",")
	}

	if o.debugParser {
		printInterfaces(stdout, pkg)
		return nil
	}

	opts := generator.Options{
		PackageName:        o.packageOut,
		PackagePath:        outputPackagePath(o, pkg, stderr),
		MockNames:          mockNames,
		Imports:            invert(cfg.Imports),
		Typed:              o.typed,
		BuildConstraint:    o.buildConstraint,
		WriteSourceComment: o.writeSourceComment,
		SourceFile:         o.source,
		SourceInterfaces:   srcInterfaces,
		WritePkgComment:    o.writePkgComment,
	}
	if o.writeCmdComment {
		name := filepath.Base(args[0])
		if runtime.GOOS == "windows" {
			name = strings.TrimSuffix(name, ".exe")
		}
		opts.Command = append([]string{name}, args[1:]...)
	}
	if o.writeGenerateDirective {
		opts.GenerateDirective = args
	}
	if o.copyrightFile != "" {
		header, err := readFileIn(filepath.Split(filepath.Clean(o.copyrightFile)))
		if err != nil {
			return fmt.Errorf("failed reading copyright file: %w", err)
		}
		opts.CopyrightHeader = string(header)
	}

	output, err := generator.Generate(pkg, opts)
	if err != nil {
		return fmt.Errorf("failed generating mock: %w", err)
	}
	return write(o.destination, output, stdout)
}

func printInterfaces(w io.Writer, pkg *loader.Package) {
	for _, iface := range pkg.Interfaces {
		fmt.Fprintf(w, "interface %s (%s)\n", iface.Name, iface.Source)
		for _, tp := range iface.TypeParams {
			fmt.Fprintf(w, "  type param %s %s\n", tp.Obj().Name(), tp.Constraint())
		}
		for _, m := range iface.Methods {
			fmt.Fprintf(w, "  - method %s%s\n", m.Name, strings.TrimPrefix(m.Sig.String(), "func"))
		}
	}
}

// outputPackagePath works out the import path of the generated package, as
// mockgen does: -self_package if given, else the destination's package if it
// has the source package's name.
func outputPackagePath(o options, pkg *loader.Package, stderr io.Writer) string {
	if o.selfPackage != "" {
		return o.selfPackage
	}
	if o.packageOut == "" || o.packageOut != pkg.Name || o.destination == "" {
		return ""
	}
	dir, err := filepath.Abs(filepath.Dir(o.destination))
	if err != nil {
		fmt.Fprintln(stderr, "mockgen: unable to determine destination file path:", err)
		return ""
	}
	p, err := packageImportPath(dir)
	if err != nil {
		fmt.Fprintln(stderr, "mockgen: unable to infer -self_package from destination file path:", err)
		return ""
	}
	return p
}

// packageImportPath derives a directory's import path: from the enclosing
// go.mod in module mode, else from its place under $GOPATH/src, as mockgen
// does.
func packageImportPath(dir string) (string, error) {
	if os.Getenv("GO111MODULE") != "off" {
		p, err := moduleImportPath(dir)
		if err == nil || !errors.Is(err, errNoModule) {
			return p, err
		}
	}
	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		gopath = build.Default.GOPATH // $HOME/go
	}
	for _, gopath := range filepath.SplitList(gopath) {
		src := filepath.Join(gopath, "src")
		if rel, err := filepath.Rel(src, dir); err == nil && rel != "." && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), nil
		}
	}
	return "", fmt.Errorf("%s is neither in a module nor under GOPATH", dir)
}

var errNoModule = errors.New("no go.mod")

func moduleImportPath(dir string) (string, error) {
	for cur := dir; ; cur = filepath.Dir(cur) {
		data, err := readFileIn(cur, "go.mod")
		if err == nil {
			rel, err := filepath.Rel(cur, dir)
			if err != nil {
				return "", err
			}
			p := modfile.ModulePath(data)
			if rel != "." {
				p += "/" + filepath.ToSlash(rel)
			}
			return p, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if cur == filepath.Dir(cur) {
			return "", errNoModule
		}
	}
}

// readFileIn reads the named file in dir. Opening dir as an os.Root keeps
// the read inside it, even when name or a symlink would lead elsewhere.
func readFileIn(dir, name string) ([]byte, error) {
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(name)
}

// write writes output to dst, or to stdout if dst is empty. An unchanged
// file is left alone, so its modification time stays the same. The file is
// opened through an os.Root on its directory, so a symlink at dst can't
// redirect the write outside that directory.
func write(dst string, output []byte, stdout io.Writer) error {
	if dst == "" {
		_, err := stdout.Write(output)
		return err
	}
	dir, name := filepath.Split(filepath.Clean(dst))
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("unable to create directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	existing, err := root.ReadFile(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed reading pre-existing destination file: %w", err)
	}
	if bytes.Equal(existing, output) {
		return nil
	}
	return root.WriteFile(name, output, 0o600)
}

// SplitSpecs splits a comma-separated interface list, ignoring commas inside
// brackets, so "Repo[int],Cache[string, int]" is two specs.
func SplitSpecs(s string) []string {
	var (
		out   []string
		depth int
		start int
	)
	for i, r := range s {
		switch r {
		case '[', '(', '{':
			depth++
		case ']', ')', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	if rest := s[start:]; strings.TrimSpace(rest) != "" || len(out) > 0 {
		out = append(out, rest)
	}
	return out
}

func parsePairs(s, what string) (map[string]string, error) {
	m := map[string]string{}
	for _, kv := range SplitSpecs(s) {
		k, v, ok := strings.Cut(kv, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return nil, fmt.Errorf("bad %s spec: %q", what, kv)
		}
		m[k] = v
	}
	return m, nil
}

func invert(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[v] = k
	}
	return out
}

func printVersion(w io.Writer) {
	version := "(unknown)"
	if bi, ok := debug.ReadBuildInfo(); ok {
		version = bi.Main.Version
	}
	fmt.Fprintln(w, version)
}
