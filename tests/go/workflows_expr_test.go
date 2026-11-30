package gcplocaltest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// tests/go is a separate Go module and cannot import the internal workflows
// package, so these tests drive the expression engine through the exprprobe
// binary built from this repo.

var (
	probeBuildOnce sync.Once
	probeBuildPath string
	probeBuildErr  error
	exprProbeDir   string
)

func findRepoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := wd
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "cmd", "gcp-local")); err == nil {
				return dir, nil
			}
		}
		dir = filepath.Dir(dir)
	}
	return "", fmt.Errorf("could not find repo root from %s", wd)
}

func probePath(t *testing.T) string {
	t.Helper()
	probeBuildOnce.Do(func() {
		root, err := findRepoRoot()
		if err != nil {
			probeBuildErr = err
			return
		}
		tmpDir, err := os.MkdirTemp("", "exprprobe-")
		if err != nil {
			probeBuildErr = err
			return
		}
		exprProbeDir = tmpDir
		probeBuildPath = filepath.Join(tmpDir, "exprprobe")
		args := []string{"build", "-o", probeBuildPath}
		if testutil.CoverDir() != "" {
			args = append(args, "-cover", "-coverpkg=./...")
		}
		args = append(args, "./internal/tools/exprprobe")
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			probeBuildErr = fmt.Errorf("build exprprobe: %v\n%s", err, out)
		}
	})
	if probeBuildErr != nil {
		t.Fatalf("build exprprobe: %v", probeBuildErr)
	}
	return probeBuildPath
}

type probeResult struct {
	stdout string
	stderr string
	code   int
}

func runProbe(t *testing.T, mode, src string, vars map[string]any) probeResult {
	t.Helper()
	in, err := json.Marshal(map[string]any{
		"mode": mode,
		"src":  src,
		"vars": vars,
	})
	if err != nil {
		t.Fatalf("marshal probe request: %v", err)
	}
	cmd := exec.Command(probePath(t))
	cmd.Stdin = bytes.NewReader(in)
	if dir := testutil.CoverDir(); dir != "" {
		cmd.Env = append(os.Environ(), "GOCOVERDIR="+dir)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("run exprprobe: %v", err)
		}
	}
	return probeResult{
		stdout: strings.TrimSuffix(stdout.String(), "\n"),
		stderr: stderr.String(),
		code:   code,
	}
}

func evalOK(t *testing.T, src string, vars map[string]any) string {
	t.Helper()
	res := runProbe(t, "expr", src, vars)
	if res.code != 0 {
		t.Fatalf("expected success, got exit %d: %s", res.code, res.stderr)
	}
	return res.stdout
}

func interpOK(t *testing.T, s string, vars map[string]any) string {
	t.Helper()
	res := runProbe(t, "str", s, vars)
	if res.code != 0 {
		t.Fatalf("expected success, got exit %d: %s", res.code, res.stderr)
	}
	return res.stdout
}

func evalErr(t *testing.T, src string, vars map[string]any) string {
	t.Helper()
	res := runProbe(t, "expr", src, vars)
	if res.code != 2 {
		t.Fatalf("expected exit 2 for %q, got exit %d: %s", src, res.code, res.stderr)
	}
	return strings.TrimSuffix(strings.TrimPrefix(res.stderr, "error: "), "\n")
}

func interpErr(t *testing.T, s string, vars map[string]any) string {
	t.Helper()
	res := runProbe(t, "str", s, vars)
	if res.code != 2 {
		t.Fatalf("expected exit 2 for %q, got exit %d: %s", s, res.code, res.stderr)
	}
	return strings.TrimSuffix(strings.TrimPrefix(res.stderr, "error: "), "\n")
}

func TestWorkflowExprLiterals(t *testing.T) {
	cases := []struct{ src, want string }{
		{"42", "42"},
		{"1.5", "1.5"},
		{"-3", "-3"},
		{"'hello'", `"hello"`},
		{`"world"`, `"world"`},
		{"true", "true"},
		{"false", "false"},
		{"null", "null"},
		{"[1, 2, 3]", "[1,2,3]"},
		{"['a', 'b']", `["a","b"]`},
		{"[1, 'x', true, null]", `[1,"x",true,null]`},
		{"[1, [2, 3]]", "[1,[2,3]]"},
		{"{a: 1}", `{"a":1}`},
		{"{b: 'two', a: 1}", `{"a":1,"b":"two"}`},
		{`{name: "alice", count: 2}`, `{"count":2,"name":"alice"}`},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			if got := evalOK(t, tc.src, nil); got != tc.want {
				t.Errorf("eval(%s) = %s, want %s", tc.src, got, tc.want)
			}
		})
	}
}

func TestWorkflowExprBinaryOperators(t *testing.T) {
	cases := []struct{ src, want string }{
		{"1 + 2", "3"},
		{"3 - 1", "2"},
		{"3 * 4", "12"},
		{"7 / 2", "3.5"},
		{"7 % 3", "1"},
		{"'a' + 'b'", `"ab"`},
		{"1 + 2 * 3", "7"},
		{"(1 + 2) * 3", "9"},
		{"-2 + 5", "3"},
		{"1 < 2", "true"},
		{"1 <= 1", "true"},
		{"2 > 1", "true"},
		{"2 >= 2", "true"},
		{"1 == 1.0", "true"},
		{"1 != 2", "true"},
		{"'a' < 'b'", "true"},
		{"'b' > 'a'", "true"},
		{"true == true", "true"},
		{"true == false", "false"},
		{"[1, 2] == [1, 2]", "true"},
		{"[1, 2] == [2, 1]", "false"},
		{"{a: 1} == {a: 1}", "true"},
		{"{a: 1} == {a: 2}", "false"},
		{"true and false", "false"},
		{"true and true", "true"},
		{"false or true", "true"},
		{"false or false", "false"},
		{"not true", "false"},
		{"!false", "true"},
		{"true && false", "false"},
		{"false || true", "true"},
		{"not (true and false)", "true"},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			if got := evalOK(t, tc.src, nil); got != tc.want {
				t.Errorf("eval(%s) = %s, want %s", tc.src, got, tc.want)
			}
		})
	}
}

func TestWorkflowExprAccess(t *testing.T) {
	vars := map[string]any{
		"x":      map[string]any{"a": 42, "b": "two"},
		"list":   []any{10, 20, 30},
		"matrix": []any{[]any{1, 2}, []any{3, 4}},
		"nested": map[string]any{
			"outer": map[string]any{"inner": "deep"},
		},
	}
	cases := []struct{ src, want string }{
		{"x", `{"a":42,"b":"two"}`},
		{"x.a", "42"},
		{`x["a"]`, "42"},
		{"x['b']", `"two"`},
		{"list[0]", "10"},
		{"list[2]", "30"},
		{"list[1] + 1", "21"},
		{"matrix[0][1]", "2"},
		{"nested.outer.inner", `"deep"`},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			if got := evalOK(t, tc.src, vars); got != tc.want {
				t.Errorf("eval(%s) = %s, want %s", tc.src, got, tc.want)
			}
		})
	}
}

func TestWorkflowExprRange(t *testing.T) {
	cases := []struct{ src, want string }{
		{"range(0, 3)", "[0,1,2]"},
		{"range(1, 4)", "[1,2,3]"},
		{"range(2, 2)", "[]"},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			if got := evalOK(t, tc.src, nil); got != tc.want {
				t.Errorf("eval(%s) = %s, want %s", tc.src, got, tc.want)
			}
		})
	}
	t.Run("var args", func(t *testing.T) {
		vars := map[string]any{"start": float64(1), "end": float64(4)}
		if got := evalOK(t, "range(start, end)", vars); got != "[1,2,3]" {
			t.Errorf("eval = %s, want [1,2,3]", got)
		}
	})
}

func TestWorkflowExprMainParams(t *testing.T) {
	vars := map[string]any{
		"main": map[string]any{
			"params": map[string]any{
				"name":  "alice",
				"count": float64(3),
			},
		},
	}
	cases := []struct{ src, want string }{
		{"main.params.name", `"alice"`},
		{"main.params.count", "3"},
		{"main.params.count * 2", "6"},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			if got := evalOK(t, tc.src, vars); got != tc.want {
				t.Errorf("eval(%s) = %s, want %s", tc.src, got, tc.want)
			}
		})
	}
}

func TestWorkflowExprInterpolation(t *testing.T) {
	vars := map[string]any{
		"name": "world",
		"a":    "x",
		"b":    float64(2),
		"list": []any{1, 2, 3},
	}
	cases := []struct{ src, want string }{
		{"Hello ${name}!", `"Hello world!"`},
		{"${a} and ${b}", `"x and 2"`},
		{"list: ${list}", `"list: [1, 2, 3]"`},
		{"${'a'}", `"a"`},
		{"no interpolation", `"no interpolation"`},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			if got := interpOK(t, tc.src, vars); got != tc.want {
				t.Errorf("interp(%s) = %s, want %s", tc.src, got, tc.want)
			}
		})
	}
}

func TestWorkflowExprExactInterpolation(t *testing.T) {
	cases := []struct {
		src  string
		vars map[string]any
		want string
	}{
		// A string that is exactly ${...} keeps the value's type.
		{"${x}", map[string]any{"x": float64(42)}, "42"},
		{"${x}", map[string]any{"x": "alice"}, `"alice"`},
		{"${x}", map[string]any{"x": true}, "true"},
		{"${x}", map[string]any{"x": []any{1, 2}}, "[1,2]"},
		// Surrounding text makes it a string template, even at the same value.
		{"${x} ", map[string]any{"x": float64(42)}, `"42 "`},
		{" prefix ${x}", map[string]any{"x": float64(42)}, `" prefix 42"`},
		{"${x} ", map[string]any{"x": "hello"}, `"hello "`},
		// A ${...} span that doesn't cover the whole string is a template.
		{"${a} }", map[string]any{"a": float64(1)}, `"1 }"`},
		{"${a}}", map[string]any{"a": float64(1)}, `"1}"`},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			if got := interpOK(t, tc.src, tc.vars); got != tc.want {
				t.Errorf("interp(%s) = %s, want %s", tc.src, got, tc.want)
			}
		})
	}
}

func TestWorkflowExprErrors(t *testing.T) {
	cases := []struct {
		src  string
		vars map[string]any
		want string
	}{
		{"nope", nil, "undefined variable: nope"},
		{"'a' + 1", nil, "invalid operands for +"},
		{"1 +", nil, "invalid expression"},
		{`"abc`, nil, "unterminated string"},
		{"1/0", nil, "division by zero"},
		{"7.5 % 2", nil, "modulo operands must be whole numbers"},
		{"range(1.5, 3)", nil, "range() arguments must be whole numbers"},
		{"range('a', 3)", nil, "range() arguments must be numbers"},
		{"range(1, 2, 3)", nil, "range() takes exactly two arguments"},
		{"x.nope", map[string]any{"x": map[string]any{"a": 1}}, "no such field: nope"},
		{"list[9]", map[string]any{"list": []any{1}}, "list index out of bounds: 9"},
		{"1 < 'a'", nil, "cannot compare"},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			if msg := evalErr(t, tc.src, tc.vars); !strings.Contains(msg, tc.want) {
				t.Errorf("eval(%s) error = %q, want substring %q", tc.src, msg, tc.want)
			}
		})
	}
	// Interpolated unknown variables fail the string too.
	if msg := interpErr(t, "${nope}", nil); !strings.Contains(msg, "undefined variable: nope") {
		t.Errorf("interp error = %q, want undefined variable: nope", msg)
	}
}
