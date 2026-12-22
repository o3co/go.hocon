package hocon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/o3co/go.hocon"
)

func mustParseCfg(t *testing.T, src string) *hocon.Config {
	t.Helper()
	cfg, err := hocon.ParseString(src)
	if err != nil {
		t.Fatalf("ParseString error: %v", err)
	}
	return cfg
}

func TestConfig_GetString(t *testing.T) {
	cfg := mustParseCfg(t, `key = "hello"`)
	if got := cfg.GetString("key"); got != "hello" {
		t.Errorf("got %q, want %q", got, "hello")
	}
}

func TestConfig_GetString_Missing_Panics(t *testing.T) {
	cfg := mustParseCfg(t, `key = "hello"`)
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic for missing key")
		}
	}()
	cfg.GetString("missing")
}

func TestConfig_GetString_Null_Panics(t *testing.T) {
	cfg := mustParseCfg(t, `key = null`)
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic for null value")
		}
	}()
	cfg.GetString("key")
}

func TestConfig_GetInt64(t *testing.T) {
	cfg := mustParseCfg(t, `n = 42`)
	if got := cfg.GetInt64("n"); got != 42 {
		t.Errorf("got %d, want 42", got)
	}
}

func TestConfig_GetInt(t *testing.T) {
	cfg := mustParseCfg(t, `n = 99`)
	if got := cfg.GetInt("n"); got != 99 {
		t.Errorf("got %d, want 99", got)
	}
}

func TestConfig_GetFloat64(t *testing.T) {
	cfg := mustParseCfg(t, `f = 3.14`)
	if got := cfg.GetFloat64("f"); got != 3.14 {
		t.Errorf("got %v, want 3.14", got)
	}
}

func TestConfig_GetBool(t *testing.T) {
	cfg := mustParseCfg(t, `b = true`)
	if !cfg.GetBool("b") {
		t.Error("expected true")
	}
}

func TestConfig_GetDuration(t *testing.T) {
	tests := []struct {
		src  string
		want time.Duration
	}{
		{`d = "10ms"`, 10 * time.Millisecond},
		{`d = "2s"`, 2 * time.Second},
		{`d = "1h"`, time.Hour},
		{`d = "1d"`, 24 * time.Hour},
	}
	for _, tc := range tests {
		cfg := mustParseCfg(t, tc.src)
		got := cfg.GetDuration("d")
		if got != tc.want {
			t.Errorf("src=%q: got %v, want %v", tc.src, got, tc.want)
		}
	}
}

func TestConfig_GetBytes(t *testing.T) {
	tests := []struct {
		src  string
		want int64
	}{
		{`b = "100B"`, 100},
		{`b = "1kB"`, 1000},
		{`b = "1KiB"`, 1024},
		{`b = "1MB"`, 1_000_000},
		{`b = "1MiB"`, 1024 * 1024},
	}
	for _, tc := range tests {
		cfg := mustParseCfg(t, tc.src)
		got := cfg.GetBytes("b")
		if got != tc.want {
			t.Errorf("src=%q: got %d, want %d", tc.src, got, tc.want)
		}
	}
}

func TestConfig_Has(t *testing.T) {
	cfg := mustParseCfg(t, "a=1\nb=null")
	if !cfg.Has("a") {
		t.Error("expected Has(a)=true")
	}
	if !cfg.Has("b") {
		t.Error("expected Has(b)=true for null value")
	}
	if cfg.Has("missing") {
		t.Error("expected Has(missing)=false")
	}
}

func TestConfig_Keys(t *testing.T) {
	cfg := mustParseCfg(t, "a=1\nb=2\nc=3")
	keys := cfg.Keys()
	if len(keys) != 3 {
		t.Fatalf("expected 3 keys, got %v", keys)
	}
	want := []string{"a", "b", "c"}
	for i, k := range want {
		if keys[i] != k {
			t.Errorf("keys[%d]=%q, want %q", i, keys[i], k)
		}
	}
}

func TestConfig_GetConfig(t *testing.T) {
	cfg := mustParseCfg(t, "server {\n  host=localhost\n  port=8080\n}")
	srv := cfg.GetConfig("server")
	if srv.GetString("host") != "localhost" {
		t.Error("expected localhost")
	}
}

func TestConfig_NestedPath(t *testing.T) {
	cfg := mustParseCfg(t, "a.b.c = 42")
	if cfg.GetInt64("a.b.c") != 42 {
		t.Error("expected 42 via nested path")
	}
}

func TestConfig_StringOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `key="val"`)
	opt := cfg.GetStringOption("key")
	if !opt.IsSome() {
		t.Error("expected Some")
	}
	v, _ := opt.Get()
	if v != "val" {
		t.Errorf("got %q", v)
	}
}

func TestConfig_StringOption_None_Missing(t *testing.T) {
	cfg := mustParseCfg(t, `key="val"`)
	if cfg.GetStringOption("missing").IsSome() {
		t.Error("expected None for missing")
	}
}

func TestConfig_StringOption_None_Null(t *testing.T) {
	cfg := mustParseCfg(t, `key=null`)
	if cfg.GetStringOption("key").IsSome() {
		t.Error("expected None for null")
	}
}

func TestConfig_GetStringSlice(t *testing.T) {
	cfg := mustParseCfg(t, `arr=["a","b","c"]`)
	s := cfg.GetStringSlice("arr")
	if len(s) != 3 || s[0] != "a" || s[2] != "c" {
		t.Errorf("unexpected: %v", s)
	}
}

func TestConfig_GetConfigSlice(t *testing.T) {
	cfg := mustParseCfg(t, `items=[{n=1},{n=2}]`)
	sl := cfg.GetConfigSlice("items")
	if len(sl) != 2 {
		t.Fatalf("expected 2, got %d", len(sl))
	}
	if sl[0].GetInt64("n") != 1 {
		t.Error("expected n=1")
	}
}

func TestConfig_EnvVarInt(t *testing.T) {
	t.Setenv("HOCON_TEST_PORT", "50052")
	cfg := mustParseCfg(t, "server {\n  port = 50051\n  port = ${?HOCON_TEST_PORT}\n}")
	if got := cfg.GetInt("server.port"); got != 50052 {
		t.Errorf("expected 50052, got %d", got)
	}
}

func TestConfig_EnvVarFloat(t *testing.T) {
	t.Setenv("HOCON_TEST_RATIO", "3.14")
	cfg := mustParseCfg(t, "ratio = 1.0\nratio = ${?HOCON_TEST_RATIO}")
	if got := cfg.GetFloat64("ratio"); got != 3.14 {
		t.Errorf("expected 3.14, got %f", got)
	}
}

func TestConfig_EnvVarBool(t *testing.T) {
	t.Setenv("HOCON_TEST_ENABLED", "true")
	cfg := mustParseCfg(t, "enabled = false\nenabled = ${?HOCON_TEST_ENABLED}")
	if got := cfg.GetBool("enabled"); !got {
		t.Errorf("expected true, got %v", got)
	}
}

func TestConfig_OptionalSubstitutionFallback(t *testing.T) {
	// Regression test: when ${?VAR} is unset, the prior value of the key must be kept.
	cfg := mustParseCfg(t, "server {\n  host = \"0.0.0.0\"\n  host = ${?HOST_UNSET_XYZ}\n}")
	got := cfg.GetString("server.host")
	if got != "0.0.0.0" {
		t.Errorf("expected \"0.0.0.0\", got %q", got)
	}
}

func TestConfig_OptionalSubstitutionFallback_SubstPrior(t *testing.T) {
	// Regression: prior value is itself a substitution (not a literal).
	// permissionVerifier.timeout should resolve via clients.default.timeout → 30s.
	src := `
clients {
  default {
    timeout = 30s
    timeout = ${?CLIENT_DEFAULT_TIMEOUT_UNSET_XYZ}
  }
  permissionVerifier {
    timeout = ${clients.default.timeout}
    timeout = ${?CLIENT_PERMISSION_VERIFIER_TIMEOUT_UNSET_XYZ}
  }
}`
	cfg := mustParseCfg(t, src)
	defaultTimeout := cfg.GetDuration("clients.default.timeout")
	if defaultTimeout.String() != "30s" {
		t.Errorf("clients.default.timeout: expected 30s, got %s", defaultTimeout)
	}
	got := cfg.GetDuration("clients.permissionVerifier.timeout")
	if got.String() != "30s" {
		t.Errorf("clients.permissionVerifier.timeout: expected 30s, got %s", got)
	}
}

func TestEmptyEnvVar(t *testing.T) {
	t.Setenv("HOCON_EMPTY", "")
	cfg, err := hocon.ParseString(`val = ${HOCON_EMPTY}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := cfg.GetString("val")
	if got != "" {
		t.Errorf("got %q, want empty string", got)
	}
}

func TestUnsetEnvVarOptional(t *testing.T) {
	const envKey = "HOCON_TEST_UNSET_VAR"
	_ = os.Unsetenv(envKey)
	t.Cleanup(func() { _ = os.Unsetenv(envKey) })
	cfg, err := hocon.ParseString(fmt.Sprintf(`val = ${?%s}`, envKey))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Has("val") {
		t.Error("expected val to not exist for unset optional env var")
	}
}

func TestEmptyEnvVarOptional(t *testing.T) {
	t.Setenv("HOCON_EMPTY_OPTIONAL", "")
	cfg, err := hocon.ParseString(`val = ${?HOCON_EMPTY_OPTIONAL}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.Has("val") {
		t.Fatal("expected val to exist for empty-but-set optional env var")
	}
	got := cfg.GetString("val")
	if got != "" {
		t.Errorf("got %q, want empty string", got)
	}
}

func TestQuotedPathLookup(t *testing.T) {
	cfg, err := hocon.ParseString(`"a.b" = 1`)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Has(`"a.b"`) {
		t.Error("expected Has to return true for quoted key")
	}
	if got := cfg.GetInt64(`"a.b"`); got != 1 {
		t.Errorf("got %d, want 1", got)
	}
}

func TestNestedQuotedPathLookup(t *testing.T) {
	cfg, err := hocon.ParseString(`server { "web.api" { port = 8080 } }`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.GetInt64(`server."web.api".port`); got != 8080 {
		t.Errorf("got %d, want 8080", got)
	}
}

func TestEscapedQuoteInPath(t *testing.T) {
	// The lexer unescapes \" → " when parsing quoted keys.
	// splitPath must do the same when scanning quoted segments.
	cfg, err := hocon.ParseString(`"a\"b" = 42`)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Has(`"a\"b"`) {
		t.Error(`expected Has to return true for key with escaped quote`)
	}
	if got := cfg.GetInt64(`"a\"b"`); got != 42 {
		t.Errorf("got %d, want 42", got)
	}
}

func TestConfig_WithFallback(t *testing.T) {
	base := mustParseCfg(t, "a=1\nb=2")
	over := mustParseCfg(t, "b=99\nc=3")
	merged := over.WithFallback(base)
	if merged.GetInt64("a") != 1 {
		t.Error("a should come from fallback")
	}
	if merged.GetInt64("b") != 99 {
		t.Error("b should be from receiver (over)")
	}
	if merged.GetInt64("c") != 3 {
		t.Error("c should be from receiver")
	}
}

// --- String concatenation ---

func TestConfig_StringConcat_AdjacentStringsPreservesSpace(t *testing.T) {
	// Whitespace between adjacent values is preserved in concatenation.
	cfg := mustParseCfg(t, `url = "http://" "example.com"`)
	if got := cfg.GetString("url"); got != "http:// example.com" {
		t.Errorf("got %q, want %q", got, "http:// example.com")
	}
}

func TestConfig_StringConcat_NoSpace(t *testing.T) {
	// Substitution immediately followed by quoted string (no space) concatenates without space.
	cfg := mustParseCfg(t, `
base = "http://example.com"
url  = ${base}"/path"
`)
	if got := cfg.GetString("url"); got != "http://example.com/path" {
		t.Errorf("got %q, want %q", got, "http://example.com/path")
	}
}

func TestConfig_StringConcat_UnquotedWords(t *testing.T) {
	// Adjacent unquoted words separated by space produce a string with that space.
	cfg := mustParseCfg(t, `msg = hello world`)
	if got := cfg.GetString("msg"); got != "hello world" {
		t.Errorf("got %q, want %q", got, "hello world")
	}
}

func TestConfig_StringConcat_SubstitutionAndLiteral(t *testing.T) {
	cfg := mustParseCfg(t, `
base = "https://api.example.com"
url  = ${base}"/users"
`)
	if got := cfg.GetString("url"); got != "https://api.example.com/users" {
		t.Errorf("got %q, want %q", got, "https://api.example.com/users")
	}
}

func TestConfig_StringConcat_ArraySelfRef(t *testing.T) {
	// Self-referential array concatenation: a = ${a}[extra] (no space — space inserts string node)
	cfg := mustParseCfg(t, `
a = [1, 2]
a = ${a}[3, 4]
`)
	got := cfg.GetInt64Slice("a")
	if len(got) != 4 || got[0] != 1 || got[3] != 4 {
		t.Errorf("got %v, want [1 2 3 4]", got)
	}
}

// --- BOM handling ---

func TestConfig_BOM_ParseFile(t *testing.T) {
	path := filepath.Join("testdata", "hocon", "bom.conf")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%v — run `make testdata` to fetch it from xx.hocon", err)
	}
	cfg, err := hocon.ParseFile(path)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if got := cfg.GetString("foo"); got != "bar" {
		t.Errorf("got %q, want %q", got, "bar")
	}
}

func TestConfig_BOM_ParseString(t *testing.T) {
	// UTF-8 BOM followed by HOCON content
	src := "\xEF\xBB\xBFfoo = bar"
	cfg, err := hocon.ParseString(src)
	if err != nil {
		t.Fatalf("ParseString with BOM: %v", err)
	}
	if got := cfg.GetString("foo"); got != "bar" {
		t.Errorf("got %q, want %q", got, "bar")
	}
}

func TestRequiredIncludeMissingFile(t *testing.T) {
	_, err := hocon.ParseString(`include required("nonexistent.conf")`)
	if err == nil {
		t.Error("expected error for missing required include")
	}
}

func TestOptionalIncludeMissingFile(t *testing.T) {
	cfg, err := hocon.ParseString("include \"nonexistent.conf\"\na = 1")
	if err != nil {
		t.Fatalf("non-required missing include should not error: %v", err)
	}
	if got := cfg.GetInt64("a"); got != 1 {
		t.Errorf("got %d, want 1", got)
	}
}

// ── Option variant tests ──────────────────────────────────────────

func TestConfig_GetInt64Option_Some(t *testing.T) {
	cfg := mustParseCfg(t, `n = 42`)
	opt := cfg.GetInt64Option("n")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if v != 42 {
		t.Errorf("got %d, want 42", v)
	}
}

func TestConfig_GetInt64Option_None(t *testing.T) {
	cfg := mustParseCfg(t, `n = 42`)
	if cfg.GetInt64Option("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetIntOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `n = 99`)
	opt := cfg.GetIntOption("n")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if v != 99 {
		t.Errorf("got %d, want 99", v)
	}
}

func TestConfig_GetIntOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `n = 99`)
	if cfg.GetIntOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetFloat64Option_Some(t *testing.T) {
	cfg := mustParseCfg(t, `f = 2.71`)
	opt := cfg.GetFloat64Option("f")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if v != 2.71 {
		t.Errorf("got %v, want 2.71", v)
	}
}

func TestConfig_GetFloat64Option_None(t *testing.T) {
	cfg := mustParseCfg(t, `f = 2.71`)
	if cfg.GetFloat64Option("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetFloat32(t *testing.T) {
	cfg := mustParseCfg(t, `f = 1.5`)
	got := cfg.GetFloat32("f")
	if got != float32(1.5) {
		t.Errorf("got %v, want 1.5", got)
	}
}

func TestConfig_GetFloat32Option_Some(t *testing.T) {
	cfg := mustParseCfg(t, `f = 0.5`)
	opt := cfg.GetFloat32Option("f")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if v != float32(0.5) {
		t.Errorf("got %v, want 0.5", v)
	}
}

func TestConfig_GetFloat32Option_None(t *testing.T) {
	cfg := mustParseCfg(t, `f = 0.5`)
	if cfg.GetFloat32Option("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetBoolOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `b = true`)
	opt := cfg.GetBoolOption("b")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if !v {
		t.Error("expected true")
	}
}

func TestConfig_GetBoolOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `b = true`)
	if cfg.GetBoolOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetDurationOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `d = "5s"`)
	opt := cfg.GetDurationOption("d")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if v != 5*time.Second {
		t.Errorf("got %v, want 5s", v)
	}
}

func TestConfig_GetDurationOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `d = "5s"`)
	if cfg.GetDurationOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetBytesOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `sz = "1kB"`)
	opt := cfg.GetBytesOption("sz")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if v != 1000 {
		t.Errorf("got %d, want 1000", v)
	}
}

func TestConfig_GetBytesOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `sz = "1kB"`)
	if cfg.GetBytesOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetStringSliceOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `arr = ["x","y"]`)
	opt := cfg.GetStringSliceOption("arr")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if len(v) != 2 || v[0] != "x" {
		t.Errorf("got %v", v)
	}
}

func TestConfig_GetStringSliceOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `arr = ["x"]`)
	if cfg.GetStringSliceOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetStringSliceOption_WrongType(t *testing.T) {
	cfg := mustParseCfg(t, `key = "not an array"`)
	opt := cfg.GetStringSliceOption("key")
	if opt.IsSome() {
		t.Error("expected None for non-array value")
	}
}

func TestConfig_GetInt64SliceOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `ns = [1, 2, 3]`)
	opt := cfg.GetInt64SliceOption("ns")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if len(v) != 3 || v[2] != 3 {
		t.Errorf("got %v", v)
	}
}

func TestConfig_GetInt64SliceOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `ns = [1]`)
	if cfg.GetInt64SliceOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetInt64SliceOption_WrongType(t *testing.T) {
	cfg := mustParseCfg(t, `key = "not an array"`)
	opt := cfg.GetInt64SliceOption("key")
	if opt.IsSome() {
		t.Error("expected None for non-array value")
	}
}

func TestConfig_GetIntSlice(t *testing.T) {
	cfg := mustParseCfg(t, `ns = [10, 20, 30]`)
	got := cfg.GetIntSlice("ns")
	if len(got) != 3 || got[0] != 10 || got[2] != 30 {
		t.Errorf("got %v", got)
	}
}

func TestConfig_GetIntSliceOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `ns = [7, 8]`)
	opt := cfg.GetIntSliceOption("ns")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if len(v) != 2 || v[0] != 7 {
		t.Errorf("got %v", v)
	}
}

func TestConfig_GetIntSliceOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `ns = [7]`)
	if cfg.GetIntSliceOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetIntSliceOption_WrongType(t *testing.T) {
	cfg := mustParseCfg(t, `key = "not an array"`)
	opt := cfg.GetIntSliceOption("key")
	if opt.IsSome() {
		t.Error("expected None for non-array value")
	}
}

func TestConfig_GetConfigOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `server { host = "localhost" }`)
	opt := cfg.GetConfigOption("server")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	sub, _ := opt.Get()
	if sub.GetString("host") != "localhost" {
		t.Error("expected localhost")
	}
}

func TestConfig_GetConfigOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `server { host = "localhost" }`)
	if cfg.GetConfigOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetConfigSliceOption_Some(t *testing.T) {
	cfg := mustParseCfg(t, `items = [{n=1},{n=2}]`)
	opt := cfg.GetConfigSliceOption("items")
	if !opt.IsSome() {
		t.Fatal("expected Some")
	}
	v, _ := opt.Get()
	if len(v) != 2 {
		t.Fatalf("expected 2 items, got %d", len(v))
	}
	if v[1].GetInt64("n") != 2 {
		t.Error("expected n=2")
	}
}

func TestConfig_GetConfigSliceOption_None(t *testing.T) {
	cfg := mustParseCfg(t, `items = [{n=1}]`)
	if cfg.GetConfigSliceOption("missing").IsSome() {
		t.Error("expected None for missing key")
	}
}

func TestConfig_GetConfigSliceOption_WrongType(t *testing.T) {
	cfg := mustParseCfg(t, `key = "not an array"`)
	opt := cfg.GetConfigSliceOption("key")
	if opt.IsSome() {
		t.Error("expected None for non-array value")
	}
}

func TestIncludePropertiesFile(t *testing.T) {
	dir := t.TempDir()
	propsFile := filepath.Join(dir, "app.properties")
	// Use ! comment and a URL value — both are legal .properties but invalid HOCON.
	if err := os.WriteFile(propsFile, []byte(
		"! bang comment\n"+
			"server.host=localhost\n"+
			"server.port=8080\n"+
			"debug=true\n"+
			"endpoint=http://example.com/api",
	), 0644); err != nil {
		t.Fatal(err)
	}
	mainFile := filepath.Join(dir, "main.conf")
	slashPropsFile := strings.ReplaceAll(propsFile, "\\", "/")
	if err := os.WriteFile(mainFile, []byte(fmt.Sprintf("include \"%s\"\napp = 1", slashPropsFile)), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := hocon.ParseFile(mainFile)
	if err != nil {
		t.Fatal(err)
	}

	if got := cfg.GetString("server.host"); got != "localhost" {
		t.Errorf("server.host=%q, want localhost", got)
	}
	if got := cfg.GetString("server.port"); got != "8080" {
		t.Errorf("server.port=%q, want 8080 (string)", got)
	}
	if got := cfg.GetString("debug"); got != "true" {
		t.Errorf("debug=%q, want true (string)", got)
	}
	if got := cfg.GetString("endpoint"); got != "http://example.com/api" {
		t.Errorf("endpoint=%q, want http://example.com/api", got)
	}
	if got := cfg.GetInt64("app"); got != 1 {
		t.Errorf("app=%d, want 1", got)
	}
}

func TestConfig_GetStringSliceOption_NumberElements(t *testing.T) {
	// After the raw-string refactor, GetStringSlice works on any scalar type
	// (returns the raw string representation). [1, 2, 3] → ["1", "2", "3"].
	cfg := mustParseCfg(t, `key = [1, 2, 3]`)
	opt := cfg.GetStringSliceOption("key")
	if opt.IsNone() {
		t.Error("expected Some for number elements (raw strings)")
	}
	v, _ := opt.Get()
	if len(v) != 3 || v[0] != "1" || v[1] != "2" || v[2] != "3" {
		t.Errorf("expected [1 2 3], got %v", v)
	}
}

func TestConfig_GetInt64SliceOption_WrongElementType(t *testing.T) {
	cfg := mustParseCfg(t, `key = ["hello", "world"]`)
	opt := cfg.GetInt64SliceOption("key")
	if opt.IsSome() {
		t.Error("expected None when array elements are not parseable as int64")
	}
}

func TestConfig_GetIntSliceOption_WrongElementType(t *testing.T) {
	cfg := mustParseCfg(t, `key = ["hello", "world"]`)
	opt := cfg.GetIntSliceOption("key")
	if opt.IsSome() {
		t.Error("expected None when array elements are not parseable as int")
	}
}

func TestConfig_GetConfigSliceOption_WrongElementType(t *testing.T) {
	cfg := mustParseCfg(t, `key = ["a", "b", "c"]`)
	opt := cfg.GetConfigSliceOption("key")
	if opt.IsSome() {
		t.Error("expected None when array elements are not objects")
	}
}

// --- Scalar raw-string preservation tests ---

func TestConfig_GetString_ReturnsRawTextForNumber(t *testing.T) {
	cfg := mustParseCfg(t, `port = 8080`)
	if got := cfg.GetString("port"); got != "8080" {
		t.Errorf("got %q, want %q", got, "8080")
	}
}

func TestConfig_GetString_ReturnsRawTextForBool(t *testing.T) {
	cfg := mustParseCfg(t, `enabled = true`)
	if got := cfg.GetString("enabled"); got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestConfig_GetString_DotPrefixedFloat(t *testing.T) {
	// ".33" must be preserved as the raw string, not normalized to "0.33".
	cfg := mustParseCfg(t, `val = .33`)
	if got := cfg.GetString("val"); got != ".33" {
		t.Errorf("got %q, want %q", got, ".33")
	}
}

func TestConfig_DotPrefixedFloat_ToObject(t *testing.T) {
	// When unmarshalled into map[string]any, ".33" should stay as a string
	// because it cannot be parsed as int and preserves the raw representation.
	cfg := mustParseCfg(t, `val = .33`)
	var m map[string]any
	if err := cfg.Unmarshal(&m); err != nil {
		t.Fatal(err)
	}
	v, ok := m["val"].(string)
	if !ok {
		t.Fatalf("unexpected type %T for val, want string", m["val"])
	}
	if v != ".33" {
		t.Errorf("got %q, want %q", v, ".33")
	}
}

func TestConfig_GetString_OctalLikePreservesLexeme(t *testing.T) {
	// S10.11 (go.hocon#133): a numeric value stringifies "as written in the
	// source file", so the stored `ScalarNode.Raw` keeps the original lexeme
	// `"0100"` for GetString / string concatenation. The numeric accessors
	// re-parse Raw, so GetInt64 still drops the leading zero (100). This
	// refines the earlier E8/F3 decision that over-canonicalized the stored
	// lexeme via `strconv.FormatInt`. (The lexer's TokenInt.Value was always
	// verbatim; parseKey reads it upstream and is unaffected.)
	cfg := mustParseCfg(t, `val = 0100`)
	if got := cfg.GetString("val"); got != "0100" {
		t.Errorf("got %q, want %q (S10.11 lexeme preserved)", got, "0100")
	}
	if got := cfg.GetInt64("val"); got != 100 {
		t.Errorf("GetInt64 got %d, want 100 (semantic value canonical)", got)
	}
}

// --- GetBool yes/no/on/off tests ---

func TestConfig_GetBool_YesNoOnOff(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{`b = yes`, true},
		{`b = Yes`, true},
		{`b = YES`, true},
		{`b = no`, false},
		{`b = No`, false},
		{`b = NO`, false},
		{`b = on`, true},
		{`b = On`, true},
		{`b = ON`, true},
		{`b = off`, false},
		{`b = Off`, false},
		{`b = OFF`, false},
		{`b = true`, true},
		{`b = false`, false},
	}
	for _, tc := range tests {
		cfg := mustParseCfg(t, tc.input)
		got := cfg.GetBool("b")
		if got != tc.want {
			t.Errorf("input=%q: got %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestConfig_GetBoolOption_YesNoOnOff(t *testing.T) {
	cfg := mustParseCfg(t, `a = yes
b = no
c = on
d = off`)
	for _, tc := range []struct {
		key  string
		want bool
	}{
		{"a", true},
		{"b", false},
		{"c", true},
		{"d", false},
	} {
		opt := cfg.GetBoolOption(tc.key)
		if opt.IsNone() {
			t.Errorf("key=%q: expected Some, got None", tc.key)
			continue
		}
		v, _ := opt.Get()
		if v != tc.want {
			t.Errorf("key=%q: got %v, want %v", tc.key, v, tc.want)
		}
	}
}

// --- Delayed merge / self-referential substitution tests ---

func TestConfig_DelayedMergeObjectWithSubstitution(t *testing.T) {
	// When a key is assigned a substitution (resolving to object) then overridden
	// with a literal object, the two objects should be deep-merged (prior as base,
	// current on top).
	cfg, err := hocon.ParseString("x={q:10}\na=${x}\na={c:3}")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.GetInt("a.q"); got != 10 {
		t.Errorf("expected a.q=10, got %d", got)
	}
	if got := cfg.GetInt("a.c"); got != 3 {
		t.Errorf("expected a.c=3, got %d", got)
	}
}

func TestConfig_LastAssignmentWinsForSubstitution(t *testing.T) {
	// When a key is overridden multiple times with substitutions, the last one wins.
	// b=${x} then b=${y} → b should be 5 (the value of y), not {q:10}.
	cfg, err := hocon.ParseString("x={q:10}\ny=5\nb=${x}\nb=${y}")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.GetInt("b"); got != 5 {
		t.Errorf("expected b=5, got %d", got)
	}
}

func TestConfig_DelayedMergeNestedSubstitution(t *testing.T) {
	// Nested delayed merge: c=${x} then c={d:600, e:${a}} where a itself
	// is a delayed merge. The substitution lookup must also apply delayed merge.
	cfg, err := hocon.ParseString("x={q:10}\na=${x}\na={c:3}\nc=${x}\nc={d:600,e:${a}}")
	if err != nil {
		t.Fatal(err)
	}
	// c should be deep-merge of {q:10} (from ${x}) and {d:600, e:{c:3,q:10}}
	if got := cfg.GetInt("c.q"); got != 10 {
		t.Errorf("expected c.q=10, got %d", got)
	}
	if got := cfg.GetInt("c.d"); got != 600 {
		t.Errorf("expected c.d=600, got %d", got)
	}
	if got := cfg.GetInt("c.e.q"); got != 10 {
		t.Errorf("expected c.e.q=10, got %d", got)
	}
	if got := cfg.GetInt("c.e.c"); got != 3 {
		t.Errorf("expected c.e.c=3, got %d", got)
	}
}

// ── Spec compliance Phase 4: S15, S17.5, S17.7, S17.8, S21.4, S21.5 ──────────────

// specIssueS17_7_8 is the GitHub issue that adjudicated S17.7/S17.8 for the
// Option accessors: returning None on an object/array type mismatch is by-design
// (a soft try-get, matching rs.hocon's get_string_option = get_string().ok());
// the spec's "conversion is an error" is satisfied by the panic accessors.
// #72 closed by-design; the additive non-panic (T, error) accessor is #142.
const specIssueS17_7_8 = 72

// TestSpec_S15_1_NumericObjectToArray verifies that an object with integer keys
// {"0":"a","1":"b"} is converted to ["a","b"] when array access is requested.
// Fixed in fix/s15-numeric-obj-array, see issue #71.
func TestSpec_S15_1_NumericObjectToArray(t *testing.T) {
	cfg := mustParseCfg(t, `arr: {"0": "a", "1": "b"}`)
	got := cfg.GetStringSlice("arr")
	want := []string{"a", "b"}
	if len(got) != len(want) {
		t.Fatalf("len=%d, want %d; got %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

// TestSpec_S15_2_ConversionIsLazy verifies that numeric-key objects are not converted
// eagerly; they remain objects until array access is attempted.
// Fixed in fix/s15-numeric-obj-array, see issue #71.
func TestSpec_S15_2_ConversionIsLazy(t *testing.T) {
	// Object with numeric keys should still be accessible as an object (lazy).
	cfg := mustParseCfg(t, `arr: {"0": "a", "1": "b"}`)
	// String access should still return "a" for key "arr.0"
	if got := cfg.GetString("arr.0"); got != "a" {
		t.Errorf("arr.0=%q, want %q", got, "a")
	}
	// Array access triggers conversion.
	got := cfg.GetStringSlice("arr")
	if len(got) != 2 {
		t.Errorf("expected 2 elements, got %d", len(got))
	}
}

// TestSpec_S15_3_ConversionInConcatenation verifies that `arr = [a] ${obj}` with a
// numeric-keyed object substitution converts and flattens to ["a","x","y"] per
// HOCON L1210. Fixed in fix/s15-numeric-obj-array, see issue #71.
func TestSpec_S15_3_ConversionInConcatenation(t *testing.T) {
	cfg := mustParseCfg(t, `
obj = {"0": "x", "1": "y"}
arr = [a] ${obj}
`)
	got := cfg.GetStringSlice("arr")
	want := []string{"a", "x", "y"}
	if len(got) != len(want) {
		t.Fatalf("len=%d want %d; got %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%q want %q", i, got[i], want[i])
		}
	}
}

// TestSpec_S15_4_EmptyObjectNotConverted verifies that an empty object {} is NOT
// converted to an array. The explicit empty-object guard in numericObjectToArray
// ensures this continues to pass after fix/s15-numeric-obj-array (#71).
func TestSpec_S15_4_EmptyObjectNotConverted(t *testing.T) {
	cfg := mustParseCfg(t, `arr: {}`)
	opt := cfg.GetStringSliceOption("arr")
	if opt.IsSome() {
		t.Errorf("expected None for empty object in array context, got Some(%v)", opt)
	}
}

// TestSpec_S15_5_NonIntegerKeysIgnored verifies that non-integer keys are skipped
// during object-to-array conversion; only integer-keyed entries appear in the result.
// Fixed in fix/s15-numeric-obj-array, see issue #71.
func TestSpec_S15_5_NonIntegerKeysIgnored(t *testing.T) {
	cfg := mustParseCfg(t, `arr: {"0": "a", "foo": "ignored", "1": "b"}`)
	got := cfg.GetStringSlice("arr")
	want := []string{"a", "b"}
	if len(got) != len(want) {
		t.Fatalf("len=%d, want %d; got %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

// TestSpec_S15_6_MissingIndicesCompacted verifies that gaps in integer keys are
// eliminated: {"0":"a","2":"c"} → ["a","c"] (not ["a",<nil>,"c"]).
// Fixed in fix/s15-numeric-obj-array, see issue #71.
func TestSpec_S15_6_MissingIndicesCompacted(t *testing.T) {
	cfg := mustParseCfg(t, `arr: {"0": "a", "2": "c"}`)
	got := cfg.GetStringSlice("arr")
	want := []string{"a", "c"}
	if len(got) != len(want) {
		t.Fatalf("len=%d, want %d; got %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

// TestSpec_S15_7_SortedByIntegerKey verifies that the resulting array is sorted by
// the integer value of each key, not by insertion order.
// Fixed in fix/s15-numeric-obj-array, see issue #71.
func TestSpec_S15_7_SortedByIntegerKey(t *testing.T) {
	cfg := mustParseCfg(t, `arr: {"1": "b", "0": "a"}`)
	got := cfg.GetStringSlice("arr")
	want := []string{"a", "b"}
	if len(got) != len(want) {
		t.Fatalf("len=%d, want %d; got %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

// TestSpec_S17_5_NullStorageSanity is a sanity check that quoted "null" is
// stored as a string scalar and the unquoted null literal is stored as null,
// not that any type-conversion path is exercised. S17.5 itself is marked ➖
// out-of-scope (see docs/spec-compliance.md): spec L1244 describes conversion
// when the null type is explicitly requested, but go.hocon's API surface has
// no "request null" accessor — GetStringOption naturally returns None for null
// values based on stored type, with no conversion from the string "null".
// Aligns with ts.hocon#90 and rs.hocon#81's identical determinations.
func TestSpec_S17_5_NullStorageSanity(t *testing.T) {
	cfgNull := mustParseCfg(t, `k: null`)
	if opt := cfgNull.GetStringOption("k"); opt.IsSome() {
		t.Errorf("null literal: expected GetStringOption=None, got Some(%v)", opt)
	}
	cfgStr := mustParseCfg(t, `k: "null"`)
	opt, ok := cfgStr.GetStringOption("k").Get()
	if !ok || opt != "null" {
		t.Errorf(`"null" string: expected GetStringOption=Some("null"), got ok=%v val=%q`, ok, opt)
	}
}

// TestSpec_S17_7_ObjectToOtherTypePanics verifies that requesting a scalar
// type from an object path panics (error), as required by HOCON spec L1254.
func TestSpec_S17_7_ObjectToOtherTypePanics(t *testing.T) {
	cfg := mustParseCfg(t, `obj: {a: 1}`)
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic when calling GetString on an object value")
		}
	}()
	cfg.GetString("obj")
}

// TestSpec_S17_7_ObjectToOtherTypeOptionReturnsNone documents that Option accessors
// return None for object→scalar mismatches. This is by-design (HOCON spec L1254):
// the spec requires the *conversion* to be an error, which the panic accessors
// satisfy; the Option family is a soft try-get that collapses absence and failed
// conversion into None, matching rs.hocon's get_string_option (= get_string().ok()).
// pin: see #72 (closed by-design); non-panic (T, error) accessor tracked in #142.
func TestSpec_S17_7_ObjectToOtherTypeOptionReturnsNone(t *testing.T) {
	_ = specIssueS17_7_8
	cfg := mustParseCfg(t, `obj: {a: 1}`)
	if cfg.GetStringOption("obj").IsSome() {
		t.Error("GetStringOption(object) should not return Some — expected None (pinned current behaviour)")
	}
	if cfg.GetInt64Option("obj").IsSome() {
		t.Error("GetInt64Option(object) should not return Some — expected None (pinned current behaviour)")
	}
	if cfg.GetBoolOption("obj").IsSome() {
		t.Error("GetBoolOption(object) should not return Some — expected None (pinned current behaviour)")
	}
}

// TestSpec_S17_8_ArrayToOtherTypePanics verifies that requesting a scalar
// type from an array path panics (error), as required by HOCON spec L1255.
func TestSpec_S17_8_ArrayToOtherTypePanics(t *testing.T) {
	cfg := mustParseCfg(t, `arr: [1,2,3]`)
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic when calling GetString on an array value")
		}
	}()
	cfg.GetString("arr")
}

// TestSpec_S17_8_ArrayToOtherTypeOptionReturnsNone documents that Option accessors
// return None for array→scalar mismatches. By-design (HOCON spec L1255): the panic
// accessors satisfy the spec's "conversion is an error"; the Option family is a soft
// try-get returning None, matching rs.hocon's get_*_option (= get_*().ok()).
// pin: see #72 (closed by-design); non-panic (T, error) accessor tracked in #142.
func TestSpec_S17_8_ArrayToOtherTypeOptionReturnsNone(t *testing.T) {
	cfg := mustParseCfg(t, `arr: [1,2,3]`)
	if cfg.GetStringOption("arr").IsSome() {
		t.Error("GetStringOption(array) should not return Some — expected None (pinned current behaviour)")
	}
	if cfg.GetInt64Option("arr").IsSome() {
		t.Error("GetInt64Option(array) should not return Some — expected None (pinned current behaviour)")
	}
}

// TestSpec_S21_4_SingleLetterByteAbbreviations verifies that single-letter byte
// abbreviations (K, k, M, m, G, g, T, t, P, p, E, e) map to powers of two,
// following the java -Xmx convention (HOCON spec L1385).
// Currently not implemented — see issue #73.
func TestSpec_S21_4_SingleLetterByteAbbreviations(t *testing.T) {
	tests := []struct {
		src  string
		want int64
	}{
		{`v: "1K"`, 1024},
		{`v: "1k"`, 1024},
		{`v: "2M"`, 2 * 1024 * 1024},
		{`v: "2m"`, 2 * 1024 * 1024},
		{`v: "1G"`, 1024 * 1024 * 1024},
		{`v: "1g"`, 1024 * 1024 * 1024},
		{`v: "1T"`, 1024 * 1024 * 1024 * 1024},
		{`v: "1t"`, 1024 * 1024 * 1024 * 1024},
		{`v: "1P"`, 1024 * 1024 * 1024 * 1024 * 1024},
		{`v: "1p"`, 1024 * 1024 * 1024 * 1024 * 1024},
		{`v: "1E"`, 1024 * 1024 * 1024 * 1024 * 1024 * 1024},
		{`v: "1e"`, 1024 * 1024 * 1024 * 1024 * 1024 * 1024},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.src, func(t *testing.T) {
			cfg := mustParseCfg(t, tc.src)
			got := cfg.GetBytes("v")
			if got != tc.want {
				t.Errorf("src=%q: got %d, want %d", tc.src, got, tc.want)
			}
		})
	}
}

// TestSpec_S21_5_FractionalByteValues isolates S21.5 (fractional values) from
// S21.4 (single-letter unit abbreviations). Cases here use units already supported
// by parseBytes (MB / MiB / KB / KiB) so that a future fix for S21.5 alone makes
// these pass — independent of whether single-letter K/M/G ever lands.
// Fractional+single-letter combinations are covered by TestSpec_S21_4 (#73).
func TestSpec_S21_5_FractionalByteValues(t *testing.T) {
	tests := []struct {
		src  string
		want int64
	}{
		{`v: "0.5kB"`, 500},
		{`v: "1.5kB"`, 1500},
		{`v: "0.5MB"`, 500_000},
		{`v: "0.5MiB"`, 512 * 1024},
		{`v: "0.5KiB"`, 512},
		{`v: "2.5KiB"`, 2560},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.src, func(t *testing.T) {
			cfg := mustParseCfg(t, tc.src)
			got := cfg.GetBytes("v")
			if got != tc.want {
				t.Errorf("src=%q: got %d, want %d", tc.src, got, tc.want)
			}
		})
	}
}

// ── S18.4 + S19.1 + S19.2: parseDuration no-unit / aliases ──────────────────

func TestParseDuration_NoUnit(t *testing.T) {
	tests := []struct {
		input string
		want  time.Duration
	}{
		{"500", 500 * time.Millisecond},
		{" 500", 500 * time.Millisecond},
		{"500 ", 500 * time.Millisecond},
		{" 500 ", 500 * time.Millisecond},
		{"-500", -500 * time.Millisecond},
	}
	for _, tc := range tests {
		cfg := mustParseCfg(t, fmt.Sprintf(`d = %q`, tc.input))
		got, ok := cfg.GetDurationOption("d").Get()
		if !ok || got != tc.want {
			t.Errorf("input %q: expected %v, got ok=%v val=%v", tc.input, tc.want, ok, got)
		}
	}
}

func TestParseDuration_NoUnit_Fractional(t *testing.T) {
	// ud05: Lightbend-faithful — fractional → scaled to nanos (500.5ms = 500500000ns)
	cfg := mustParseCfg(t, `d = "500.5"`)
	got, ok := cfg.GetDurationOption("d").Get()
	want := time.Duration(500500000)
	if !ok || got != want {
		t.Errorf("'500.5': expected %v, got ok=%v val=%v", want, ok, got)
	}
}

func TestParseDuration_NanoAliases(t *testing.T) {
	for _, unit := range []string{"nano", "nanos"} {
		cfg := mustParseCfg(t, fmt.Sprintf(`d = "1%s"`, unit))
		got, ok := cfg.GetDurationOption("d").Get()
		if !ok || got != time.Nanosecond {
			t.Errorf("%q: expected %v, got ok=%v val=%v", unit, time.Nanosecond, ok, got)
		}
	}
}

func TestParseDuration_MicroAliases(t *testing.T) {
	for _, unit := range []string{"us", "micro", "micros", "microsecond", "microseconds"} {
		cfg := mustParseCfg(t, fmt.Sprintf(`d = "1%s"`, unit))
		got, ok := cfg.GetDurationOption("d").Get()
		if !ok || got != time.Microsecond {
			t.Errorf("%q: expected %v, got ok=%v val=%v", unit, time.Microsecond, ok, got)
		}
	}
}

// ── S18.4: parseBytes no-unit + negative accessor rejection ──────────────────

func TestParseBytes_NoUnit(t *testing.T) {
	tests := []struct {
		input string
		want  int64
	}{
		{"1024", 1024},
		{" 1024 ", 1024},
		{"1024.5", 1024}, // truncated toward zero
	}
	for _, tc := range tests {
		cfg := mustParseCfg(t, fmt.Sprintf(`b = %q`, tc.input))
		got, ok := cfg.GetBytesOption("b").Get()
		if !ok || got != tc.want {
			t.Errorf("%q: expected %d, got ok=%v val=%d", tc.input, tc.want, ok, got)
		}
	}
}

func TestParseBytes_NegativeAccessorRejects(t *testing.T) {
	cfg := mustParseCfg(t, `b = "-1"`)
	if cfg.GetBytesOption("b").IsSome() {
		t.Error("GetBytesOption must return None for negative byte size")
	}
}

func TestParseBytes_NegativeAccessorPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("GetBytes must panic for negative byte size")
		}
	}()
	cfg := mustParseCfg(t, `b = "-1"`)
	_ = cfg.GetBytes("b")
}

// TestParseDuration_TrailingWSThenGarbage verifies the trailing-WS-after-unit
// loop in parseDuration is exercised (HOCON_WS between the unit and a trailing
// garbage token must be consumed before the unexpected-characters check fires).
func TestParseDuration_TrailingWSThenGarbage(t *testing.T) {
	cfg := mustParseCfg(t, `d = "500ms \tfoo"`)
	got := cfg.GetDurationOption("d")
	if got.IsSome() {
		t.Errorf("expected None for trailing garbage, got %v", got)
	}
}

// TestParseBytes_TrailingWSThenGarbage verifies the trailing-WS-after-unit
// loop in parseBytes is exercised.
func TestParseBytes_TrailingWSThenGarbage(t *testing.T) {
	cfg := mustParseCfg(t, `b = "1024B \tfoo"`)
	got := cfg.GetBytesOption("b")
	if got.IsSome() {
		t.Errorf("expected None for trailing garbage, got %v", got)
	}
}

// TestParseDuration_MultiByteWS verifies that multi-byte UTF-8 HOCON whitespace
// characters (NBSP U+00A0, EM space U+2003) are correctly decoded in the
// byte-indexed scanner between the number and unit tokens.
func TestParseDuration_MultiByteWS(t *testing.T) {
	nbsp := " " // U+00A0 NON-BREAKING SPACE (UTF-8: 0xC2 0xA0)
	emsp := " " // U+2003 EM SPACE (UTF-8: 0xE2 0x80 0x83)
	tests := []struct {
		name  string
		input string
		want  time.Duration
	}{
		{"nbsp-between-number-and-unit", "500" + nbsp + "ms", 500 * time.Millisecond},
		{"emsp-between-number-and-unit", "1" + emsp + "s", time.Second},
		{"nbsp-leading-trailing", nbsp + "500" + nbsp, 500 * time.Millisecond},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			cfg := mustParseCfg(t, fmt.Sprintf(`d = %q`, tc.input))
			got, ok := cfg.GetDurationOption("d").Get()
			if !ok || got != tc.want {
				t.Errorf("input %q: expected %v, got ok=%v val=%v", tc.input, tc.want, ok, got)
			}
		})
	}
}

// TestParseBytes_MultiByteWS verifies that multi-byte UTF-8 HOCON whitespace
// characters are correctly decoded in parseBytes' byte-indexed scanner.
func TestParseBytes_MultiByteWS(t *testing.T) {
	emsp := " " // U+2003 EM SPACE
	tests := []struct {
		name  string
		input string
		want  int64
	}{
		{"emsp-between-number-and-unit", "1" + emsp + "kB", 1000},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			cfg := mustParseCfg(t, fmt.Sprintf(`b = %q`, tc.input))
			got, ok := cfg.GetBytesOption("b").Get()
			if !ok || got != tc.want {
				t.Errorf("input %q: expected %d, got ok=%v val=%d", tc.input, tc.want, ok, got)
			}
		})
	}
}

// A surrogate-pair escape in an include name names the decoded file
// (o3co/xx.hocon#134).
func TestIncludeNameWithSurrogatePairEscape(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "\U0001F600.conf"), []byte("x = 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainFile := filepath.Join(dir, "main.conf")
	if err := os.WriteFile(mainFile, []byte(`include required("\uD83D\uDE00.conf")`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := hocon.ParseFile(mainFile)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if got := cfg.GetInt("x"); got != 1 {
		t.Errorf("x = %d, want 1", got)
	}
}
