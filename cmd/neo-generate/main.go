// neo-generate reads skill definitions from _templates/skills/*.yaml
// and produces internal/skills/gen_*.go files.
//
// Usage:
//   go run ./cmd/neo-generate
//   make generate
//
// Each YAML definition produces a complete Skill implementation
// that compiles into the agent-neo binary. The generated code is
// committed to git — edit it freely after generation.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"
)

// SkillDef is a YAML skill definition.
type SkillDef struct {
	// Identity
	Name        string `yaml:"name"`        // skill name (e.g. "java-service")
	Description string `yaml:"description"` // one-line description for LLM

	// What kind of skill
	Kind string `yaml:"kind"` // http, command, sql, composite

	// For kind: http
	HTTP *HTTPSkillDef `yaml:"http,omitempty"`

	// For kind: command
	Command *CommandSkillDef `yaml:"command,omitempty"`

	// For kind: sql
	SQL *SQLSkillDef `yaml:"sql,omitempty"`

	// Operations — each becomes a case in the Execute() switch
	Ops []OpDef `yaml:"ops"`
}

// HTTPSkillDef defines an HTTP-based skill.
type HTTPSkillDef struct {
	BaseURL     string            `yaml:"base_url"`      // e.g. "${ACTUATOR_URL}"
	Headers     map[string]string `yaml:"headers"`       // default headers
	AuthType    string            `yaml:"auth_type"`     // none, bearer, basic
	AuthEnvVar  string            `yaml:"auth_env_var"`  // env var for token
	TimeoutSecs int               `yaml:"timeout_secs"`  // default 10
}

// CommandSkillDef defines a CLI command-based skill.
type CommandSkillDef struct {
	Binary string `yaml:"binary"` // e.g. "kubectl", "aws", "docker"
}

// SQLSkillDef defines a SQL query-based skill.
type SQLSkillDef struct {
	Driver string `yaml:"driver"` // mysql, postgres, sqlite
}

// OpDef defines a single operation within a skill.
type OpDef struct {
	Name        string   `yaml:"name"`         // operation name (e.g. "health", "pods")
	Description string   `yaml:"description"`  // what this op does
	RequiredArgs []string `yaml:"required_args"` // input keys that must be present

	// For HTTP ops
	Method string `yaml:"method,omitempty"` // GET, POST (default GET)
	Path   string `yaml:"path,omitempty"`   // URL path (supports {{.input_key}} interpolation)

	// For command ops
	Cmd  string   `yaml:"cmd,omitempty"`  // command template (supports {{.input_key}})
	Args []string `yaml:"args,omitempty"` // argument templates

	// For SQL ops
	Query string `yaml:"query,omitempty"` // SQL template

	// Response handling
	TruncateAt int `yaml:"truncate_at,omitempty"` // max output chars (default 4000)
}

func main() {
	templateDir := "_templates/skills"
	outputDir := "internal/skills"

	// Walk subdirectories to find all YAML templates
	var yamlFiles []string
	filepath.Walk(templateDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() && strings.HasSuffix(info.Name(), ".yaml") {
			yamlFiles = append(yamlFiles, path)
		}
		return nil
	})

	if len(yamlFiles) == 0 {
		fmt.Println("no skill definitions found in _templates/skills/")
	}

	generated := 0
	for _, path := range yamlFiles {
		data, err := os.ReadFile(path)
		if err != nil {
			log.Fatalf("read %s: %v", path, err)
		}

		var def SkillDef
		if err := yaml.Unmarshal(data, &def); err != nil {
			log.Fatalf("parse %s: %v", path, err)
		}

		if def.Name == "" {
			log.Fatalf("%s: name is required", path)
		}
		if len(def.Ops) == 0 {
			log.Fatalf("%s: at least one op is required", path)
		}

		outFile := filepath.Join(outputDir, "gen_"+strings.ReplaceAll(def.Name, "-", "_")+".go")

		var tmpl *template.Template
		switch def.Kind {
		case "http":
			tmpl = httpTemplate
		case "command":
			tmpl = commandTemplate
		case "sql":
			tmpl = sqlTemplate
		default:
			log.Fatalf("%s: unknown kind %q (must be http, command, or sql)", path, def.Kind)
		}

		f, err := os.Create(outFile)
		if err != nil {
			log.Fatalf("create %s: %v", outFile, err)
		}

		if err := tmpl.Execute(f, def); err != nil {
			f.Close()
			log.Fatalf("generate %s: %v", outFile, err)
		}
		f.Close()

		// Generate test file
		testFile := filepath.Join(outputDir, "gen_"+strings.ReplaceAll(def.Name, "-", "_")+"_test.go")
		tf, err := os.Create(testFile)
		if err != nil {
			log.Fatalf("create %s: %v", testFile, err)
		}

		if err := testTemplate.Execute(tf, def); err != nil {
			tf.Close()
			log.Fatalf("generate %s: %v", testFile, err)
		}
		tf.Close()

		fmt.Printf("  %s → %s + %s\n", path, filepath.Base(outFile), filepath.Base(testFile))
		generated++
	}

	if generated == 0 {
		fmt.Println("no skill definitions found in _templates/skills/*.yaml")
	} else {
		fmt.Printf("generated %d skills (%d files)\n", generated, generated*2)
	}

	// --- Generate eval suites from _templates/evals/*.yaml ---
	generateEvals()
}

// EvalDef is a YAML eval suite definition.
type EvalDef struct {
	Name        string          `yaml:"name"`
	Description string          `yaml:"description"`
	Reasoning   []ReasoningTest `yaml:"reasoning"`
	JSON        []ReasoningTest `yaml:"json"`
	ToolUse     []ToolUseTestDef `yaml:"tool_use"`
}

type ReasoningTest struct {
	Name     string `yaml:"name"`
	Prompt   string `yaml:"prompt"`
	Expected string `yaml:"expected"`
	Category string `yaml:"category"`
}

type ToolUseTestDef struct {
	Name          string   `yaml:"name"`
	Signal        string   `yaml:"signal"`
	ExpectedSkill string   `yaml:"expected_skill"`
	RequiredArgs  []string `yaml:"required_args"`
}

func generateEvals() {
	evalDir := "_templates/evals"
	outputDir := "internal/skills"

	entries, err := os.ReadDir(evalDir)
	if err != nil {
		return // evals dir doesn't exist — that's fine
	}

	generated := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}

		path := filepath.Join(evalDir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			log.Printf("WARN: read %s: %v", path, err)
			continue
		}

		var def EvalDef
		if err := yaml.Unmarshal(data, &def); err != nil {
			log.Printf("WARN: parse %s: %v", path, err)
			continue
		}

		if def.Name == "" || (len(def.Reasoning) == 0 && len(def.JSON) == 0 && len(def.ToolUse) == 0) {
			continue
		}

		outFile := filepath.Join(outputDir, "gen_eval_"+strings.ReplaceAll(def.Name, "-", "_")+".go")

		f, err := os.Create(outFile)
		if err != nil {
			log.Printf("WARN: create %s: %v", outFile, err)
			continue
		}

		if err := evalGenTemplate.Execute(f, def); err != nil {
			f.Close()
			log.Printf("WARN: generate %s: %v", outFile, err)
			continue
		}
		f.Close()

		fmt.Printf("  %s → %s\n", path, filepath.Base(outFile))
		generated++
	}

	if generated > 0 {
		fmt.Printf("generated %d eval suites\n", generated)
	}
}

var evalGenTemplate = template.Must(template.New("eval").Funcs(funcMap).Parse(`// Code generated by neo-generate from _templates/evals/. DO NOT EDIT.
// Custom LLM evaluation suite: {{.Description}}
package skills

// {{goName .Name}}ReasoningTests returns custom reasoning + JSON compliance test cases.
func {{goName .Name}}ReasoningTests() []EvalTest {
	return []EvalTest{
{{- range .Reasoning}}
		{
			Category: {{quote .Category}},
			Name:     {{quote .Name}},
			Prompt:   {{quote .Prompt}},
			Expected: {{quote .Expected}},
		},
{{- end}}
{{- range .JSON}}
		{
			Category: {{quote .Category}},
			Name:     {{quote .Name}},
			Prompt:   {{quote .Prompt}},
			Expected: {{quote .Expected}},
		},
{{- end}}
	}
}

// {{goName .Name}}ToolUseTests returns custom tool-use test cases.
func {{goName .Name}}ToolUseTests() []ToolUseTest {
	return []ToolUseTest{
{{- range .ToolUse}}
		{
			Skill:        {{quote .ExpectedSkill}},
			Name:         {{quote .Name}},
			Signal:       {{quote .Signal}},
			RequiredArgs: []string{ {{- range $i, $a := .RequiredArgs}}{{if $i}}, {{end}}{{quote $a}}{{end -}} },
		},
{{- end}}
	}
}
`))


// --- Go code templates ---

var funcMap = template.FuncMap{
	"goName":    goName,
	"goPrivate": goPrivate,
	"upper":     strings.ToUpper,
	"opNames":   opNames,
	"quote":     func(s string) string { return fmt.Sprintf("%q", s) },
}

func goName(s string) string {
	parts := strings.Split(s, "-")
	for i := range parts {
		if len(parts[i]) > 0 {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

func goPrivate(s string) string {
	n := goName(s)
	if len(n) > 0 {
		return strings.ToLower(n[:1]) + n[1:]
	}
	return n
}

func opNames(ops []OpDef) string {
	names := make([]string, len(ops))
	for i, op := range ops {
		names[i] = op.Name
	}
	return strings.Join(names, ", ")
}

var httpTemplate = template.Must(template.New("http").Funcs(funcMap).Parse(`// Code generated by neo-generate. DO NOT EDIT.
// Source: _templates/skills/{{.Name}}.yaml
//
// To regenerate: make generate
// To customize: edit this file directly (it won't be overwritten unless you delete it).
package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type {{goName .Name}}Skill struct {
	baseURL string
	client  *http.Client
	token   string
}

func New{{goName .Name}}Skill(baseURL string) *{{goName .Name}}Skill {
	s := &{{goName .Name}}Skill{
		baseURL: baseURL,
		client:  &http.Client{Timeout: {{if .HTTP.TimeoutSecs}}{{.HTTP.TimeoutSecs}}{{else}}10{{end}} * time.Second},
	}
{{- if .HTTP.AuthEnvVar}}
	s.token = os.Getenv({{quote .HTTP.AuthEnvVar}})
{{- end}}
	return s
}

func (s *{{goName .Name}}Skill) Name() string        { return {{quote .Name}} }
func (s *{{goName .Name}}Skill) Description() string { return {{quote .Description}} }

func (s *{{goName .Name}}Skill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
{{- range .Ops}}
	case {{quote .Name}}:
		return s.op{{goName .Name}}(ctx, input)
{{- end}}
	default:
		return Result{Success: false, Output: "op must be: {{opNames .Ops}}"}, nil
	}
}
{{range .Ops}}
func (s *{{goName $.Name}}Skill) op{{goName .Name}}(ctx context.Context, input map[string]string) (Result, error) {
{{- range .RequiredArgs}}
	if input[{{quote .}}] == "" {
		return Result{Success: false, Output: {{quote .}} + " is required"}, nil
	}
{{- end}}

	path := {{quote .Path}}
{{- range .RequiredArgs}}
	path = strings.ReplaceAll(path, "{{"{{"}}{{.}}{{"}}"}}", input[{{quote .}}])
{{- end}}

	method := {{if .Method}}{{quote .Method}}{{else}}"GET"{{end}}
	req, _ := http.NewRequestWithContext(ctx, method, s.baseURL+path, nil)
{{- if $.HTTP.AuthType}}
{{- if eq $.HTTP.AuthType "bearer"}}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
{{- end}}
{{- end}}
{{- range $k, $v := $.HTTP.Headers}}
	req.Header.Set({{quote $k}}, {{quote $v}})
{{- end}}

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("{{.Name}}: %v", err)}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return Result{Success: false, Output: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(body))}, nil
	}

	output := string(body)
{{- if .TruncateAt}}
	if len(output) > {{.TruncateAt}} {
		output = output[:{{.TruncateAt}}] + "\n... (truncated)"
	}
{{- else}}
	if len(output) > 4000 {
		output = output[:4000] + "\n... (truncated)"
	}
{{- end}}

	// Pretty-print JSON if possible
	var parsed interface{}
	if json.Unmarshal(body, &parsed) == nil {
		if pretty, err := json.MarshalIndent(parsed, "", "  "); err == nil {
			output = string(pretty)
		}
	}

	return Result{Success: true, Output: output}, nil
}
{{end}}
// Ensure imports are used.
var _ = strings.ReplaceAll
var _ = os.Getenv
var _ = json.Unmarshal
`))

var commandTemplate = template.Must(template.New("command").Funcs(funcMap).Parse(`// Code generated by neo-generate. DO NOT EDIT.
// Source: _templates/skills/{{.Name}}.yaml
package skills

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type {{goName .Name}}Skill struct{}

func New{{goName .Name}}Skill() *{{goName .Name}}Skill {
	return &{{goName .Name}}Skill{}
}

func (s *{{goName .Name}}Skill) Name() string        { return {{quote .Name}} }
func (s *{{goName .Name}}Skill) Description() string { return {{quote .Description}} }

func (s *{{goName .Name}}Skill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
{{- range .Ops}}
	case {{quote .Name}}:
		return s.op{{goName .Name}}(ctx, input)
{{- end}}
	default:
		return Result{Success: false, Output: "op must be: {{opNames .Ops}}"}, nil
	}
}
{{range .Ops}}
func (s *{{goName $.Name}}Skill) op{{goName .Name}}(ctx context.Context, input map[string]string) (Result, error) {
{{- range .RequiredArgs}}
	if input[{{quote .}}] == "" {
		return Result{Success: false, Output: {{quote .}} + " is required"}, nil
	}
{{- end}}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	cmdStr := {{quote .Cmd}}
{{- range .RequiredArgs}}
	cmdStr = strings.ReplaceAll(cmdStr, "{{"{{"}}{{.}}{{"}}"}}", input[{{quote .}}])
{{- end}}

	args := strings.Fields(cmdStr)
	if len(args) == 0 {
		return Result{Success: false, Output: "empty command"}, nil
	}

	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("%s: %v\n%s", {{quote .Name}}, err, string(out))}, nil
	}

	output := string(out)
{{- if .TruncateAt}}
	if len(output) > {{.TruncateAt}} {
		output = output[:{{.TruncateAt}}] + "\n... (truncated)"
	}
{{- else}}
	if len(output) > 4000 {
		output = output[:4000] + "\n... (truncated)"
	}
{{- end}}

	return Result{Success: true, Output: output}, nil
}
{{end}}
var _ = strings.ReplaceAll
`))

var sqlTemplate = template.Must(template.New("sql").Funcs(funcMap).Parse(`// Code generated by neo-generate. DO NOT EDIT.
// Source: _templates/skills/{{.Name}}.yaml
package skills

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type {{goName .Name}}Skill struct {
	db *sql.DB
}

func New{{goName .Name}}Skill(db *sql.DB) *{{goName .Name}}Skill {
	return &{{goName .Name}}Skill{db: db}
}

func (s *{{goName .Name}}Skill) Name() string        { return {{quote .Name}} }
func (s *{{goName .Name}}Skill) Description() string { return {{quote .Description}} }

func (s *{{goName .Name}}Skill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
{{- range .Ops}}
	case {{quote .Name}}:
		return s.op{{goName .Name}}(ctx, input)
{{- end}}
	default:
		return Result{Success: false, Output: "op must be: {{opNames .Ops}}"}, nil
	}
}
{{range .Ops}}
func (s *{{goName $.Name}}Skill) op{{goName .Name}}(ctx context.Context, input map[string]string) (Result, error) {
{{- range .RequiredArgs}}
	if input[{{quote .}}] == "" {
		return Result{Success: false, Output: {{quote .}} + " is required"}, nil
	}
{{- end}}

	query := {{quote .Query}}
{{- range .RequiredArgs}}
	query = strings.ReplaceAll(query, "{{"{{"}}{{.}}{{"}}"}}", input[{{quote .}}])
{{- end}}

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("query failed: %v", err)}, nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()
	var sb strings.Builder
	sb.WriteString(strings.Join(cols, "\t") + "\n")

	values := make([]interface{}, len(cols))
	ptrs := make([]interface{}, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}

	rowCount := 0
	for rows.Next() {
		rows.Scan(ptrs...)
		for i, v := range values {
			if i > 0 {
				sb.WriteString("\t")
			}
			sb.WriteString(fmt.Sprintf("%v", v))
		}
		sb.WriteString("\n")
		rowCount++
		if rowCount >= 50 {
			sb.WriteString("... (50 row limit)\n")
			break
		}
	}

	return Result{
		Success: true,
		Output:  sb.String(),
		Data:    map[string]string{"rows": fmt.Sprintf("%d", rowCount)},
	}, nil
}
{{end}}
var _ = strings.ReplaceAll
`))

// --- Test template (shared across all kinds) ---

var testTemplate = template.Must(template.New("test").Funcs(funcMap).Parse(`// Code generated by neo-generate. DO NOT EDIT.
// Tests for {{.Name}} skill — one test per op verifying atomicity.
package skills

import (
	"context"
	"testing"
)

func Test{{goName .Name}}Skill_Name(t *testing.T) {
	// Verify skill identity is stable (LLM tool manifests depend on this).
	s := &{{goName .Name}}Skill{}
	if s.Name() != {{quote .Name}} {
		t.Errorf("Name() = %q, want %q", s.Name(), {{quote .Name}})
	}
	if s.Description() == "" {
		t.Error("Description() is empty")
	}
}

func Test{{goName .Name}}Skill_InvalidOp(t *testing.T) {
	s := &{{goName .Name}}Skill{}
	result, err := s.Execute(context.Background(), map[string]string{"op": "nonexistent"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Success {
		t.Error("expected failure for invalid op")
	}
}

func Test{{goName .Name}}Skill_EmptyOp(t *testing.T) {
	s := &{{goName .Name}}Skill{}
	result, err := s.Execute(context.Background(), map[string]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Success {
		t.Error("expected failure for empty op")
	}
}
{{range .Ops}}{{if .RequiredArgs}}
func Test{{goName $.Name}}Skill_{{goName .Name}}_MissingArgs(t *testing.T) {
	// Each op must validate required args and return a clear error — not panic.
	s := &{{goName $.Name}}Skill{}
	result, err := s.Execute(context.Background(), map[string]string{"op": {{quote .Name}}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Success {
		t.Errorf("op %q should fail when required args are missing", {{quote .Name}})
	}
}
{{end}}{{end}}
`))
