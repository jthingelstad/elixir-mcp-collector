package envfile

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte("ENVFILE_TEST_A=one\nENVFILE_TEST_B=emcg_two\n# comment\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil { // WriteFile honours umask
		t.Fatal(err)
	}
	return p
}

func mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestLoadSetsVariablesWithoutOverriding(t *testing.T) {
	t.Setenv("ENVFILE_TEST_A", "")
	t.Setenv("ENVFILE_TEST_B", "already")
	r := Load(write(t, 0o600), true)
	if !r.Found || r.Loose || r.Warning() != "" {
		t.Fatalf("a private file is no finding: %+v", r)
	}
	if os.Getenv("ENVFILE_TEST_A") != "one" || os.Getenv("ENVFILE_TEST_B") != "already" {
		t.Fatalf("got A=%q B=%q", os.Getenv("ENVFILE_TEST_A"), os.Getenv("ENVFILE_TEST_B"))
	}
}

func TestMissingFileIsEnvOnly(t *testing.T) {
	r := Load(filepath.Join(t.TempDir(), "nope"), true)
	if r.Found || r.Warning() != "" {
		t.Fatalf("%+v", r)
	}
}

// Weak permissions are repaired, not refused: a collector that ran with a
// 0644 .env before an automatic update keeps running after it.
func TestLooseFileIsTightenedAndReported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes; Windows ACLs are install.ps1's")
	}
	for _, tc := range []struct{ before, after os.FileMode }{
		{0o644, 0o600}, {0o640, 0o600}, {0o604, 0o600}, {0o660, 0o600}, {0o444, 0o400},
	} {
		p := write(t, tc.before)
		r := Load(p, true)
		if !r.Loose || !r.Repaired || r.Mode != tc.before {
			t.Fatalf("%o: %+v", tc.before, r)
		}
		if got := mode(t, p); got != tc.after {
			t.Fatalf("%o: tightened to %o, want %o", tc.before, got, tc.after)
		}
		w := r.Warning()
		if !strings.Contains(w, "tightened to") || !strings.Contains(w, p) {
			t.Fatalf("warning should say what changed: %q", w)
		}
	}
}

// Doctor loads without repair: it reports and leaves the box alone.
func TestLooseFileWithoutRepairIsOnlyReported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	p := write(t, 0o644)
	r := Load(p, false)
	if !r.Loose || r.Repaired || mode(t, p) != 0o644 {
		t.Fatalf("%+v mode %o", r, mode(t, p))
	}
	if !strings.Contains(r.Warning(), "chmod 600 "+p) {
		t.Fatalf("%q", r.Warning())
	}
}

func TestWarningNeverCarriesAValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	t.Setenv("ENVFILE_TEST_A", "")
	t.Setenv("ENVFILE_TEST_B", "")
	r := Load(write(t, 0o644), true)
	if w := r.Warning(); strings.Contains(w, "emcg_two") || strings.Contains(w, "one\n") {
		t.Fatalf("secret in warning: %q", w)
	}
}

// What operators actually write: a UTF-8 BOM from a Windows editor,
// quoted values, `export`, stray spaces. Each used to lose the variable
// or keep characters that are not part of the secret.
func TestLoadReadsTheFormsOperatorsWrite(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for _, tc := range []struct{ name, file, want string }{
		{"plain", "ENVFILE_T=abc\n", "abc"},
		{"bom on the first line", bom + "ENVFILE_T=abc\n", "abc"},
		{"bom and CRLF", bom + "ENVFILE_T=abc\r\n", "abc"},
		{"double quotes", `ENVFILE_T="abc"` + "\n", "abc"},
		{"single quotes", "ENVFILE_T='abc'\n", "abc"},
		{"only one pair is stripped", `ENVFILE_T=""abc""` + "\n", `"abc"`},
		{"unmatched quotes are kept", `ENVFILE_T="abc'` + "\n", `"abc'`},
		{"a lone quote is kept", `ENVFILE_T="` + "\n", `"`},
		{"quotes keep inner spaces", `ENVFILE_T=" a b "` + "\n", " a b "},
		{"export", "export ENVFILE_T=abc\n", "abc"},
		{"export, tab, quotes", "export\tENVFILE_T=\"abc\"\n", "abc"},
		{"leading spaces", "   ENVFILE_T=abc\n", "abc"},
		{"trailing spaces", "ENVFILE_T=abc  \t\n", "abc"},
		{"space after the equals sign", "ENVFILE_T= abc\n", "abc"},
		{"everything at once", bom + "  export ENVFILE_T='abc'  \r\n", "abc"},
		{"no final newline", "ENVFILE_T=abc", "abc"},
		{"a value with = and #", "ENVFILE_T=a=b#c\n", "a=b#c"},
		{"empty", "ENVFILE_T=\n", ""},
		{"empty quotes", `ENVFILE_T=""` + "\n", ""},
		{"comment", "# ENVFILE_T=abc\n", ""},
		{"lower-case name is not ours", "envfile_t=abc\n", ""},
		{"export without a name", "export =abc\n", ""},
		{"a bom is only skipped at the start", "X_UNUSED=1\n" + bom + "ENVFILE_T=abc\n", ""},
		{"the first of two wins", "ENVFILE_T=abc\nENVFILE_T=def\n", "abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENVFILE_T", "")
			t.Setenv("X_UNUSED", "")
			p := filepath.Join(t.TempDir(), ".env")
			if err := os.WriteFile(p, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			r := Load(p, false)
			if r.Err != nil {
				t.Fatalf("Err = %v", r.Err)
			}
			if got := os.Getenv("ENVFILE_T"); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// A line longer than the scanner's 64 KB stops the read. That used to be
// silent: every variable after it was simply missing. What came before
// the line is still loaded, and the error says the file was cut short
// without carrying any of it.
func TestLoadReportsAFileItCouldNotReadToTheEnd(t *testing.T) {
	t.Setenv("ENVFILE_T", "")
	t.Setenv("ENVFILE_AFTER", "")
	p := filepath.Join(t.TempDir(), ".env")
	long := strings.Repeat("s3cret", 20_000)
	if err := os.WriteFile(p, []byte("ENVFILE_T=abc\nJUNK="+long+"\nENVFILE_AFTER=lost\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := Load(p, false)
	if r.Err == nil {
		t.Fatal("a file that could not be read to the end must say so")
	}
	if w := r.ReadWarning(); strings.Contains(w, "s3cret") || !strings.Contains(w, p) {
		t.Fatalf("the warning names the file and carries none of it: %q", w)
	}
	if (Result{Path: p}).ReadWarning() != "" {
		t.Fatal("a file read to its end is no finding")
	}
	if os.Getenv("ENVFILE_T") != "abc" || os.Getenv("ENVFILE_AFTER") != "" {
		t.Fatalf("T=%q AFTER=%q", os.Getenv("ENVFILE_T"), os.Getenv("ENVFILE_AFTER"))
	}
}
