// Package surface_test checks that the exported API of the public packages
// does not expose types from internal packages.
//
// It loads every package of the module with go list and type checks it with
// go/importer's "source" importer, so it adds no module dependency. A public
// package must not mention a type from a github.com/BeatGlow/audio/.../internal/...
// package in an exported function signature, method, struct field,
// interface method, type alias, constant, variable or type definition.
package surface_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"os/exec"
	"sort"
	"strings"
	"testing"
)

const (
	modulePath = "github.com/BeatGlow/audio"
	root       = "../../.."
)

// allowed lists today's offenders as "package identifier", where package is
// relative to the module root and identifier is Name, Type.Field or
// Type.Method. The test fails when an entry no longer applies, so the list
// only shrinks. It must stay empty.
var allowed = map[string]bool{}

type listed struct {
	ImportPath string
	Dir        string
	Name       string
}

func isInternal(path string) bool {
	if !strings.HasPrefix(path, modulePath+"/") {
		return false
	}
	rest := strings.TrimPrefix(path, modulePath+"/")
	return rest == "internal" || strings.HasPrefix(rest, "internal/") ||
		strings.Contains(rest, "/internal/") || strings.HasSuffix(rest, "/internal")
}

func isCommand(p listed) bool {
	rest := strings.TrimPrefix(p.ImportPath, modulePath)
	return p.Name == "main" || rest == "/cmd" || strings.HasPrefix(rest, "/cmd/")
}

func publicPackages(t *testing.T) []listed {
	t.Helper()
	cmd := exec.Command("go", "list", "-json=ImportPath,Dir,Name", "./...")
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.Bytes())
	}
	var packages []listed
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p listed
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		if !isInternal(p.ImportPath) && !isCommand(p) {
			packages = append(packages, p)
		}
	}
	return packages
}

// internalIn reports the first internal package type that typ mentions, as
// a path-qualified name, or "" if there is none. Named types are not
// expanded: only the reference and its type arguments count.
func internalIn(typ types.Type, seen map[types.Type]bool) string {
	if typ == nil || seen[typ] {
		return ""
	}
	seen[typ] = true
	switch t := typ.(type) {
	case *types.Alias:
		if obj := t.Obj(); obj.Pkg() != nil && isInternal(obj.Pkg().Path()) {
			return obj.Pkg().Path() + "." + obj.Name()
		}
		for i := range t.TypeArgs().Len() {
			if s := internalIn(t.TypeArgs().At(i), seen); s != "" {
				return s
			}
		}
		return internalIn(types.Unalias(t), seen)
	case *types.Named:
		if obj := t.Obj(); obj.Pkg() != nil && isInternal(obj.Pkg().Path()) {
			return obj.Pkg().Path() + "." + obj.Name()
		}
		for i := range t.TypeArgs().Len() {
			if s := internalIn(t.TypeArgs().At(i), seen); s != "" {
				return s
			}
		}
	case *types.Pointer:
		return internalIn(t.Elem(), seen)
	case *types.Slice:
		return internalIn(t.Elem(), seen)
	case *types.Array:
		return internalIn(t.Elem(), seen)
	case *types.Chan:
		return internalIn(t.Elem(), seen)
	case *types.Map:
		if s := internalIn(t.Key(), seen); s != "" {
			return s
		}
		return internalIn(t.Elem(), seen)
	case *types.Tuple:
		for v := range t.Variables() {
			if s := internalIn(v.Type(), seen); s != "" {
				return s
			}
		}
	case *types.Signature:
		for _, list := range []*types.Tuple{t.Params(), t.Results()} {
			if s := internalIn(list, seen); s != "" {
				return s
			}
		}
		for p := range t.TypeParams().TypeParams() {
			if s := internalIn(p, seen); s != "" {
				return s
			}
		}
	case *types.TypeParam:
		return internalIn(t.Constraint(), seen)
	case *types.Struct:
		for f := range t.Fields() {
			if f.Exported() {
				if s := internalIn(f.Type(), seen); s != "" {
					return s
				}
			}
		}
	case *types.Interface:
		for m := range t.ExplicitMethods() {
			if m.Exported() {
				if s := internalIn(m.Type(), seen); s != "" {
					return s
				}
			}
		}
		for i := range t.NumEmbeddeds() {
			if s := internalIn(t.EmbeddedType(i), seen); s != "" {
				return s
			}
		}
	case *types.Union:
		for i := range t.Len() {
			if s := internalIn(t.Term(i).Type(), seen); s != "" {
				return s
			}
		}
	}
	return ""
}

func mention(typ types.Type) string { return internalIn(typ, map[types.Type]bool{}) }

// offenders returns identifier -> internal type for one package.
func offenders(pkg *types.Package) map[string]string {
	found := map[string]string{}
	add := func(id string, typ types.Type) {
		if s := mention(typ); s != "" {
			found[id] = s
		}
	}
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		tn, isType := obj.(*types.TypeName)
		if !isType {
			add(name, obj.Type()) // Func, Var, Const.
			continue
		}
		if tn.IsAlias() {
			add(name, tn.Type())
			continue
		}
		named, ok := tn.Type().(*types.Named)
		if !ok {
			continue
		}
		for p := range named.TypeParams().TypeParams() {
			add(name, p.Constraint())
		}
		switch u := named.Underlying().(type) {
		case *types.Struct:
			for f := range u.Fields() {
				if f.Exported() {
					add(name+"."+f.Name(), f.Type())
				}
			}
		case *types.Interface:
			for m := range u.ExplicitMethods() {
				if m.Exported() {
					add(name+"."+m.Name(), m.Type())
				}
			}
			for i := range u.NumEmbeddeds() {
				add(name, u.EmbeddedType(i))
			}
		default:
			add(name, u)
		}
		if _, isInterface := named.Underlying().(*types.Interface); !isInterface {
			methods := types.NewMethodSet(types.NewPointer(named))
			for sel := range methods.Methods() {
				if m := sel.Obj(); m.Exported() {
					add(name+"."+m.Name(), m.Type())
				}
			}
		}
	}
	return found
}

func TestPublicSurfaceHasNoInternalTypes(t *testing.T) {
	packages := publicPackages(t)
	if len(packages) < 20 {
		t.Fatalf("found only %d public packages", len(packages))
	}
	fset := token.NewFileSet()
	imp, ok := importer.ForCompiler(fset, "source", nil).(types.ImporterFrom)
	if !ok {
		t.Fatal("source importer does not implement ImporterFrom")
	}
	used := map[string]bool{}
	var failures []string
	for _, p := range packages {
		pkg, err := imp.ImportFrom(p.ImportPath, p.Dir, 0)
		if err != nil {
			t.Errorf("load %s: %v", p.ImportPath, err)
			continue
		}
		short := strings.TrimPrefix(strings.TrimPrefix(p.ImportPath, modulePath), "/")
		if short == "" {
			short = "."
		}
		for id, typ := range offenders(pkg) {
			key := short + " " + id
			if allowed[key] {
				used[key] = true
				continue
			}
			failures = append(failures, fmt.Sprintf("%s exposes %s", key, typ))
		}
	}
	sort.Strings(failures)
	for _, f := range failures {
		t.Error(f)
	}
	var stale []string
	for key := range allowed {
		if !used[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	for _, key := range stale {
		t.Errorf("allowlist entry %q no longer applies; remove it", key)
	}
}
