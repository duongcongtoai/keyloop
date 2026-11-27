package main

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strings"
)

// Options configures a single godoc check run.
type Options struct {
	Repo              string
	Base              string
	Head              string
	Include           []string
	Exclude           []string
	ExportedOnly      bool
	RequireNamePrefix bool
}

// Violation describes one newly added declaration without a usable godoc comment.
type Violation struct {
	File        string  `json:"file"`
	Line        int     `json:"line"`
	Column      int     `json:"column"`
	Declaration string  `json:"declaration"`
	Name        string  `json:"name"`
	Receiver    *string `json:"receiver"`
	Parent      *string `json:"parent"`
	Exported    bool    `json:"exported"`
	Kind        string  `json:"kind"`
	Message     string  `json:"message"`
	Suggestion  string  `json:"suggestion"`
}

// Skipped describes a file that was not checked.
type Skipped struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

// Summary aggregates counters for the report.
type Summary struct {
	FilesScanned    int `json:"files_scanned"`
	NewDeclarations int `json:"new_declarations"`
	Documented      int `json:"documented"`
	Violations      int `json:"violations"`
}

// Result is the full machine-readable result of a check.
type Result struct {
	Version    int         `json:"version"`
	Repo       string      `json:"repo"`
	Base       string      `json:"base"`
	Head       string      `json:"head"`
	Status     string      `json:"status"`
	Summary    Summary     `json:"summary"`
	Violations []Violation `json:"violations"`
	Skipped    []Skipped   `json:"skipped,omitempty"`
}

type declInfo struct {
	identity    string
	declaration string
	name        string
	receiver    string
	// parent is the owning type for fields and interface methods.
	parent      string
	prefixNames []string
	file        string
	line        int
	column      int
	exported    bool
	doc         *ast.CommentGroup
}

const (
	statusPassed = "passed"
	statusFailed = "failed"

	kindMissingGodoc      = "missing_godoc"
	kindMissingNamePrefix = "doc_missing_name_prefix"

	declFunc            = "func"
	declMethod          = "method"
	declType            = "type"
	declField           = "field"
	declConst           = "const"
	declVar             = "var"
	declInterfaceMethod = "interface_method"
)

var defaultExcludes = []string{
	"vendor/**",
	"**/*.pb.go",
	"**/*_generated.go",
	"**/*.gen.go",
	"**/node_modules/**",
}

// Run performs the AST diff between base and head and validates godoc coverage
// for every newly added declaration: funcs, methods, types, struct fields,
// interface methods, consts and vars.
func Run(ctx context.Context, opts Options) (*Result, error) {
	baseRev := normalizeRev(opts.Base)
	headRev := normalizeRev(opts.Head)
	if baseRev == headRev {
		return nil, fmt.Errorf("base and head resolve to the same revision %q", baseRev)
	}

	repoRoot, err := resolveRepoRoot(ctx, opts.Repo)
	if err != nil {
		return nil, err
	}

	baseDisplay := baseRev
	if baseRev != worktreeRev {
		if sha, shaErr := gitOutput(ctx, repoRoot, "rev-parse", baseRev); shaErr == nil {
			if resolved := strings.TrimSpace(string(sha)); resolved != "" {
				baseDisplay = resolved
			}
		}
	}

	include := opts.Include
	if len(include) == 0 {
		include = []string{"**/*.go"}
	}
	includeSet, err := newGlobSet(include)
	if err != nil {
		return nil, err
	}

	exclude := opts.Exclude
	if len(exclude) == 0 {
		exclude = defaultExcludes
	}
	excludeSet, err := newGlobSet(exclude)
	if err != nil {
		return nil, err
	}

	headAll, err := listGoFiles(ctx, repoRoot, headRev)
	if err != nil {
		return nil, fmt.Errorf("listing head files: %w", err)
	}

	var headFiles []string
	var skipped []Skipped
	for _, file := range headAll {
		if !includeSet.match(file) {
			continue
		}
		if excludeSet.match(file) {
			if len(skipped) < 50 {
				skipped = append(skipped, Skipped{File: file, Reason: "excluded_glob"})
			}
			continue
		}
		headFiles = append(headFiles, file)
	}

	baseAll, err := listGoFiles(ctx, repoRoot, baseRev)
	if err != nil {
		return nil, fmt.Errorf("listing base files: %w", err)
	}

	var baseFiles []string
	for _, file := range baseAll {
		if !includeSet.match(file) || excludeSet.match(file) {
			continue
		}
		baseFiles = append(baseFiles, file)
	}

	baseDecls, err := collectDeclarations(ctx, repoRoot, baseRev, baseFiles)
	if err != nil {
		return nil, fmt.Errorf("parsing base revision: %w", err)
	}

	headDecls, err := collectDeclarations(ctx, repoRoot, headRev, headFiles)
	if err != nil {
		return nil, fmt.Errorf("parsing head revision: %w", err)
	}

	result := &Result{
		Version:    1,
		Repo:       repoRoot,
		Base:       baseDisplay,
		Head:       headRev,
		Status:     statusPassed,
		Violations: []Violation{},
		Skipped:    skipped,
		Summary:    Summary{FilesScanned: len(headFiles)},
	}

	for _, decl := range headDecls {
		if _, existed := baseDecls[decl.identity]; existed {
			continue
		}
		result.Summary.NewDeclarations++

		if opts.ExportedOnly && !decl.exported {
			continue
		}

		violation := validateGodoc(decl, opts.RequireNamePrefix)
		if violation == nil {
			result.Summary.Documented++
			continue
		}

		result.Violations = append(result.Violations, *violation)
	}

	result.Summary.Violations = len(result.Violations)
	if result.Summary.Violations > 0 {
		sortViolations(result.Violations)
		result.Status = statusFailed
	}

	return result, nil
}

func collectDeclarations(ctx context.Context, repoRoot, rev string, files []string) (map[string]declInfo, error) {
	decls := make(map[string]declInfo, len(files))
	fset := token.NewFileSet()

	for _, file := range files {
		src, err := readFileAt(ctx, repoRoot, rev, file)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}

		parsed, err := parser.ParseFile(fset, file, src, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}

		dir := path.Dir(file)
		for _, decl := range parsed.Decls {
			switch node := decl.(type) {
			case *ast.FuncDecl:
				addFuncDecl(decls, fset, dir, file, node)

			case *ast.GenDecl:
				switch node.Tok {
				case token.TYPE:
					for _, spec := range node.Specs {
						typeSpec, ok := spec.(*ast.TypeSpec)
						if !ok {
							continue
						}
						addTypeDecl(decls, fset, dir, file, node, typeSpec)
					}
				case token.CONST, token.VAR:
					addValueDecls(decls, fset, dir, file, node)
				}
			}
		}
	}

	return decls, nil
}

func addFuncDecl(decls map[string]declInfo, fset *token.FileSet, dir, file string, node *ast.FuncDecl) {
	receiver := receiverType(node)
	declaration := declFunc
	if receiver != "" {
		declaration = declMethod
	}

	info := declInfo{
		identity:    declarationIdentity(dir, declaration, receiver, node.Name.Name),
		declaration: declaration,
		name:        node.Name.Name,
		receiver:    receiver,
		prefixNames: []string{node.Name.Name},
		file:        file,
		line:        fset.Position(node.Pos()).Line,
		column:      fset.Position(node.Pos()).Column,
		exported:    ast.IsExported(node.Name.Name),
		doc:         node.Doc,
	}
	decls[info.identity] = info
}

func addTypeDecl(decls map[string]declInfo, fset *token.FileSet, dir, file string, genDecl *ast.GenDecl, spec *ast.TypeSpec) {
	doc := spec.Doc
	// For a single unparenthesized declaration the doc comment is attached to
	// the GenDecl instead of the TypeSpec.
	if doc == nil && len(genDecl.Specs) == 1 {
		doc = genDecl.Doc
	}

	name := spec.Name.Name
	info := declInfo{
		identity:    declarationIdentity(dir, declType, "", name),
		declaration: declType,
		name:        name,
		prefixNames: []string{name},
		file:        file,
		line:        fset.Position(spec.Pos()).Line,
		column:      fset.Position(spec.Pos()).Column,
		exported:    ast.IsExported(name),
		doc:         doc,
	}
	decls[info.identity] = info

	switch expr := spec.Type.(type) {
	case *ast.StructType:
		addStructFields(decls, fset, dir, file, name, expr)
	case *ast.InterfaceType:
		addInterfaceMethods(decls, fset, dir, file, name, expr)
	}
}

func addStructFields(decls map[string]declInfo, fset *token.FileSet, dir, file, typeName string, structType *ast.StructType) {
	for _, field := range structType.Fields.List {
		if len(field.Names) == 0 {
			name := embeddedFieldName(field.Type)
			if name == "" {
				continue
			}
			info := declInfo{
				identity:    declarationIdentity(dir, declField, typeName, name),
				declaration: declField,
				name:        name,
				parent:      typeName,
				prefixNames: []string{name},
				file:        file,
				line:        fset.Position(field.Pos()).Line,
				column:      fset.Position(field.Pos()).Column,
				exported:    ast.IsExported(name),
				doc:         field.Doc,
			}
			decls[info.identity] = info
			continue
		}

		names := make([]string, 0, len(field.Names))
		for _, ident := range field.Names {
			names = append(names, ident.Name)
		}

		for _, ident := range field.Names {
			info := declInfo{
				identity:    declarationIdentity(dir, declField, typeName, ident.Name),
				declaration: declField,
				name:        ident.Name,
				parent:      typeName,
				prefixNames: names,
				file:        file,
				line:        fset.Position(ident.Pos()).Line,
				column:      fset.Position(ident.Pos()).Column,
				exported:    ast.IsExported(ident.Name),
				doc:         field.Doc,
			}
			decls[info.identity] = info
		}
	}
}

func addInterfaceMethods(decls map[string]declInfo, fset *token.FileSet, dir, file, typeName string, interfaceType *ast.InterfaceType) {
	for _, field := range interfaceType.Methods.List {
		// Unnamed fields are embedded interfaces or type-set constraints.
		if len(field.Names) == 0 {
			continue
		}

		name := field.Names[0].Name
		info := declInfo{
			identity:    declarationIdentity(dir, declInterfaceMethod, typeName, name),
			declaration: declInterfaceMethod,
			name:        name,
			parent:      typeName,
			prefixNames: []string{name},
			file:        file,
			line:        fset.Position(field.Pos()).Line,
			column:      fset.Position(field.Pos()).Column,
			exported:    ast.IsExported(name),
			doc:         field.Doc,
		}
		decls[info.identity] = info
	}
}

func addValueDecls(decls map[string]declInfo, fset *token.FileSet, dir, file string, genDecl *ast.GenDecl) {
	declaration := declConst
	if genDecl.Tok == token.VAR {
		declaration = declVar
	}

	for _, spec := range genDecl.Specs {
		valueSpec, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}

		doc := valueSpec.Doc
		if doc == nil && len(genDecl.Specs) == 1 {
			doc = genDecl.Doc
		}

		names := make([]string, 0, len(valueSpec.Names))
		for _, ident := range valueSpec.Names {
			names = append(names, ident.Name)
		}

		for _, ident := range valueSpec.Names {
			info := declInfo{
				identity:    declarationIdentity(dir, declaration, "", ident.Name),
				declaration: declaration,
				name:        ident.Name,
				prefixNames: names,
				file:        file,
				line:        fset.Position(ident.Pos()).Line,
				column:      fset.Position(ident.Pos()).Column,
				exported:    ast.IsExported(ident.Name),
				doc:         doc,
			}
			decls[info.identity] = info
		}
	}
}

func receiverType(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}

	receiver := fd.Recv.List[0].Type
	for {
		switch expr := receiver.(type) {
		case *ast.StarExpr:
			receiver = expr.X
		case *ast.ParenExpr:
			receiver = expr.X
		case *ast.IndexExpr:
			receiver = expr.X
		case *ast.IndexListExpr:
			receiver = expr.X
		default:
			ident, ok := receiver.(*ast.Ident)
			if !ok {
				return ""
			}
			return ident.Name
		}
	}
}

func embeddedFieldName(expr ast.Expr) string {
	switch node := expr.(type) {
	case *ast.Ident:
		return node.Name
	case *ast.StarExpr:
		return embeddedFieldName(node.X)
	case *ast.ParenExpr:
		return embeddedFieldName(node.X)
	case *ast.SelectorExpr:
		return node.Sel.Name
	case *ast.IndexExpr:
		return embeddedFieldName(node.X)
	case *ast.IndexListExpr:
		return embeddedFieldName(node.X)
	default:
		return ""
	}
}

func declarationIdentity(dir, declaration, parent, name string) string {
	dir = strings.TrimPrefix(path.Clean(dir), "./")
	if dir == "." {
		dir = ""
	}
	if parent != "" {
		return dir + "#" + declaration + ":" + parent + "." + name
	}
	return dir + "#" + declaration + ":" + name
}

func declarationLabel(declaration string) string {
	if declaration == declInterfaceMethod {
		return "interface method"
	}
	return declaration
}

func displayName(decl declInfo) string {
	if decl.receiver != "" {
		return "(" + decl.receiver + ")." + decl.name
	}
	if decl.parent != "" {
		return decl.parent + "." + decl.name
	}
	return decl.name
}

func validateGodoc(decl declInfo, requireNamePrefix bool) *Violation {
	var receiverPtr, parentPtr *string
	if decl.receiver != "" {
		receiverCopy := decl.receiver
		receiverPtr = &receiverCopy
	}
	if decl.parent != "" {
		parentCopy := decl.parent
		parentPtr = &parentCopy
	}

	prefixNames := decl.prefixNames
	if len(prefixNames) == 0 {
		prefixNames = []string{decl.name}
	}

	if !hasProseDoc(decl.doc) {
		return &Violation{
			File:        decl.file,
			Line:        decl.line,
			Column:      decl.column,
			Declaration: decl.declaration,
			Name:        decl.name,
			Receiver:    receiverPtr,
			Parent:      parentPtr,
			Exported:    decl.exported,
			Kind:        kindMissingGodoc,
			Message:     fmt.Sprintf("new %s %s has no doc comment", declarationLabel(decl.declaration), displayName(decl)),
			Suggestion:  fmt.Sprintf("// %s ...", decl.name),
		}
	}

	if requireNamePrefix && !docStartsWithAny(decl.doc, prefixNames) {
		return &Violation{
			File:        decl.file,
			Line:        decl.line,
			Column:      decl.column,
			Declaration: decl.declaration,
			Name:        decl.name,
			Receiver:    receiverPtr,
			Parent:      parentPtr,
			Exported:    decl.exported,
			Kind:        kindMissingNamePrefix,
			Message:     fmt.Sprintf("doc comment for %s must start with %q", displayName(decl), decl.name),
			Suggestion:  fmt.Sprintf("// %s ...", decl.name),
		}
	}

	return nil
}

func hasProseDoc(doc *ast.CommentGroup) bool {
	for _, line := range docLines(doc) {
		if line == "" || isDirective(line) {
			continue
		}
		return true
	}
	return false
}

func docStartsWithAny(doc *ast.CommentGroup, names []string) bool {
	for _, line := range docLines(doc) {
		if line == "" || isDirective(line) {
			continue
		}
		first, _, _ := strings.Cut(line, " ")
		first = strings.TrimSuffix(first, ":")
		first = strings.TrimSuffix(first, ",")
		for _, name := range names {
			if first == name {
				return true
			}
		}
		return false
	}
	return false
}

func docLines(doc *ast.CommentGroup) []string {
	if doc == nil {
		return nil
	}

	var lines []string
	for _, comment := range doc.List {
		text := comment.Text
		switch {
		case strings.HasPrefix(text, "//"):
			text = strings.TrimPrefix(text, "//")
		case strings.HasPrefix(text, "/*"):
			text = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
		}
		for _, line := range strings.Split(text, "\n") {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

var directivePrefixes = []string{
	"go:",
	"line ",
	"line\t",
	"nolint",
	"lint:",
	"+build",
	"export ",
	"cgo ",
	"extern ",
	"#",
}

func isDirective(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	for _, prefix := range directivePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func sortViolations(violations []Violation) {
	sort.SliceStable(violations, func(i, j int) bool {
		if violations[i].File != violations[j].File {
			return violations[i].File < violations[j].File
		}
		return violations[i].Line < violations[j].Line
	})
}
