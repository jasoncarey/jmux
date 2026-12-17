package review

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	tree := reviewTree{root: root}
	if err := root.Symlink(t.TempDir(), "outside"); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{
		"done",
		`{}`, `{"findings":null}`, `{"error":"failed","findings":[]}`,
		`{"findings":[{"path":"../escape","line":1,"message":"bad"}]}`,
		`{"findings":[{"path":"outside/file","line":1,"message":"bad"}]}`,
		`{"findings":[{"path":"a","line":0,"message":"bad"}]}`,
		`{"findings":[{"path":"a","line":1,"message":"bad\nextra"}]}`,
		`{"findings":[]} {}`,
	} {
		if _, err := tree.parse(t.Context(), []byte(data)); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
	for _, data := range []string{`{"findings":[]}`, `{"findings":[{"path":"new file","line":2,"message":"bad"}]}`} {
		if _, err := tree.parse(t.Context(), []byte(data)); err != nil {
			t.Errorf("%s: %s", data, err)
		}
	}
	mixed := []byte(`{"findings":[
		{"path":"outside/file","line":1,"message":"unsafe"},
		{"path":"safe","line":2,"message":"keep"},
		{"path":"file","line":"invalid","message":"bad"}
	]}`)
	got, err := tree.parse(t.Context(), mixed)
	if err == nil || len(got) != 1 || got[0].Path != "safe" {
		t.Fatalf("mixed reply: %v, %v", got, err)
	}
}

func TestReviewerOutputLimit(t *testing.T) {
	var w output
	reader := io.LimitReader(strings.NewReader(strings.Repeat("x", (1<<20)+1)), (1<<20)+1)
	if _, err := io.Copy(&w, reader); err == nil {
		t.Fatal("oversized reply accepted")
	}
}

func TestUntracked(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "binary"), []byte{0xff}, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../missing", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	files, err := readFiles(t.Context(), dir, []string{"binary", "link"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Mode != "100755" || files[0].Content != "/w==" || files[0].Encoding != "base64" || files[1].Mode != "120000" || files[1].Content != "../missing" {
		t.Fatalf("got %+v", files)
	}
	if _, err := readFiles(t.Context(), dir, []string{"binary"}, 0); err == nil {
		t.Fatal("oversized file accepted")
	}
}

func TestLocalPaths(t *testing.T) {
	status := "# stash 1\x00# future header\x00" +
		"1 .M SC.. 160000 160000 160000 a b new commit\x00" +
		"1 .M S.M. 160000 160000 160000 a b modified files\x00" +
		"1 .M S..U 160000 160000 160000 a b extra files\x00" +
		"? ordinary/file\x00? nested/\x00"
	paths, dirty, err := localPaths(status)
	if err != nil || strings.Join(paths, ",") != "ordinary/file" || strings.Join(dirty, ",") != "modified files,extra files" {
		t.Fatalf("paths %q, dirty %q, error %v", paths, dirty, err)
	}
}
