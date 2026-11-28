package cnb

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/internal/model"
	"github.com/OpenListTeam/OpenList/v4/internal/stream"
	git "github.com/go-git/go-git/v5"
	gitcfg "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-resty/resty/v2"
)

func TestWriteGitFileAndCopyWorktree(t *testing.T) {
	root := t.TempDir()
	fileStream := &stream.FileStream{
		Obj: &model.Object{
			Name: "hello.txt",
			Size: 5,
		},
		Reader: io.NopCloser(bytes.NewReader([]byte("hello"))),
	}
	if err := writeGitFile(context.Background(), root, "docs/hello.txt", fileStream, func(float64) {}); err != nil {
		t.Fatalf("writeGitFile returned error: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "docs", "hello.txt"))
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("written content = %q, want hello", got)
	}

	src := filepath.Join(root, "docs", "hello.txt")
	dst := filepath.Join(root, "copy", "hello.txt")
	if err := copyInWorktree(root, "docs/hello.txt", "copy/hello.txt"); err != nil {
		t.Fatalf("copyInWorktree returned error: %v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("copy modified source: %v", err)
	}
	got, err = os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read copied file: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("copied content = %q, want hello", got)
	}
}

func TestStagePathRejectsEscapes(t *testing.T) {
	root := t.TempDir()
	repo, err := git.PlainInit(root, false)
	if err != nil {
		t.Fatalf("init repository: %v", err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatalf("open worktree: %v", err)
	}
	if err := moveInWorktree(root, "../outside", "inside"); err == nil {
		t.Fatal("moveInWorktree accepted path escape")
	}
	if err := stagePath(wt, root, "../outside"); err == nil {
		t.Fatal("stagePath accepted path escape")
	}
}

func TestRawURLUsesPublicGitHost(t *testing.T) {
	d := &Cnb{Addition: Addition{
		Repo: "freefree.ilz/storage",
		Ref:  "main",
	}}
	got := d.rawURL("/windows/7z2501-x64.exe")
	want := "https://cnb.cool/freefree.ilz/storage/-/git/raw/main/windows/7z2501-x64.exe"
	if got != want {
		t.Fatalf("rawURL = %q, want %q", got, want)
	}

	d.GitURL = "https://cnb.cool/freefree.ilz/storage.git"
	if got := d.rawURL("/windows/7z2501-x64.exe"); got != want {
		t.Fatalf("rawURL with GitURL = %q, want %q", got, want)
	}
}

func TestTemporaryCloneWriteOperations(t *testing.T) {
	base := t.TempDir()
	barePath := initBareRepository(t, base)
	d := &Cnb{Addition: Addition{
		Repo:           "org/repo.git",
		Ref:            "main",
		GitURL:         "file://" + barePath,
		CommitterName:  "OpenList Test",
		CommitterEmail: "openlist@example.com",
		Endpoint:       "https://api.cnb.cool",
	}}
	d.client = resty.New()
	if err := d.initClient(); err != nil {
		t.Fatalf("initClient: %v", err)
	}
	d.branchRef = plumbing.NewBranchReferenceName("main")
	ctx := context.Background()
	root := &model.Object{Path: "/", Name: "", IsFolder: true}

	if _, err := d.Put(ctx, root, testStream("hello.txt", "hello"), func(float64) {}); err != nil {
		t.Fatalf("Put hello: %v", err)
	}
	assertBareFile(t, barePath, "hello.txt", "hello")

	docs, err := d.MakeDir(ctx, root, "docs")
	if err != nil {
		t.Fatalf("MakeDir docs: %v", err)
	}
	assertBareFile(t, barePath, "docs/.gitkeep", "")

	if _, err := d.Put(ctx, docs, testStream("a.txt", "aaa"), func(float64) {}); err != nil {
		t.Fatalf("Put docs/a.txt: %v", err)
	}
	assertBareFile(t, barePath, "docs/a.txt", "aaa")

	if _, err := d.Rename(ctx, &model.Object{Path: "/docs/a.txt", Name: "a.txt", Size: 3, IsFolder: false}, "b.txt"); err != nil {
		t.Fatalf("Rename docs/a.txt: %v", err)
	}
	assertBareMissing(t, barePath, "docs/a.txt")
	assertBareFile(t, barePath, "docs/b.txt", "aaa")

	if _, err := d.Move(ctx, &model.Object{Path: "/docs/b.txt", Name: "b.txt", Size: 3}, root); err != nil {
		t.Fatalf("Move docs/b.txt: %v", err)
	}
	assertBareMissing(t, barePath, "docs/b.txt")
	assertBareFile(t, barePath, "b.txt", "aaa")

	copyDir := &model.Object{Path: "/docs", Name: "docs", IsFolder: true}
	if _, err := d.Copy(ctx, &model.Object{Path: "/b.txt", Name: "b.txt", Size: 3}, copyDir); err != nil {
		t.Fatalf("Copy b.txt into docs: %v", err)
	}
	assertBareFile(t, barePath, "docs/b.txt", "aaa")

	if err := d.Remove(ctx, &model.Object{Path: "/docs/b.txt", Name: "b.txt", Size: 3}); err != nil {
		t.Fatalf("Remove docs/b.txt: %v", err)
	}
	assertBareMissing(t, barePath, "docs/b.txt")

	if err := d.Remove(ctx, &model.Object{Path: "/docs", Name: "docs", IsFolder: true}); err != nil {
		t.Fatalf("Remove docs: %v", err)
	}
	assertBareMissing(t, barePath, "docs")
}

func testStream(name, content string) *stream.FileStream {
	return &stream.FileStream{
		Obj:    &model.Object{Name: name, Size: int64(len(content))},
		Reader: io.NopCloser(bytes.NewReader([]byte(content))),
	}
}

func initBareRepository(t *testing.T, base string) string {
	t.Helper()
	barePath := filepath.Join(base, "org", "repo.git")
	if err := os.MkdirAll(filepath.Dir(barePath), 0o755); err != nil {
		t.Fatalf("mkdir bare parent: %v", err)
	}
	if _, err := git.PlainInit(barePath, true); err != nil {
		t.Fatalf("init bare repository: %v", err)
	}

	seedPath := filepath.Join(base, "seed")
	seed, err := git.PlainInit(seedPath, false)
	if err != nil {
		t.Fatalf("init seed repository: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seedPath, "README.md"), []byte("seed"), 0o644); err != nil {
		t.Fatalf("write seed file: %v", err)
	}
	wt, err := seed.Worktree()
	if err != nil {
		t.Fatalf("seed worktree: %v", err)
	}
	if _, err := wt.Add("README.md"); err != nil {
		t.Fatalf("seed add: %v", err)
	}
	if _, err := wt.Commit("seed", &git.CommitOptions{Author: &object.Signature{Name: "seed", Email: "seed@example.com"}}); err != nil {
		t.Fatalf("seed commit: %v", err)
	}
	remote, err := seed.CreateRemote(&gitcfg.RemoteConfig{Name: "origin", URLs: []string{barePath}})
	if err != nil {
		t.Fatalf("seed remote: %v", err)
	}
	if err := remote.Push(&git.PushOptions{RefSpecs: []gitcfg.RefSpec{"refs/heads/master:refs/heads/main"}}); err != nil {
		t.Fatalf("seed push: %v", err)
	}
	bare, err := git.PlainOpen(barePath)
	if err != nil {
		t.Fatalf("open bare repository: %v", err)
	}
	if err := bare.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName("main"))); err != nil {
		t.Fatalf("set bare HEAD: %v", err)
	}
	return barePath
}

func assertBareFile(t *testing.T, barePath, name, want string) {
	t.Helper()
	tmp := t.TempDir()
	if _, err := git.PlainClone(tmp, false, &git.CloneOptions{
		URL:           "file://" + barePath,
		ReferenceName: plumbing.NewBranchReferenceName("main"),
		SingleBranch:  true,
	}); err != nil {
		t.Fatalf("clone bare for %s: %v", name, err)
	}
	got, err := os.ReadFile(filepath.Join(tmp, filepath.FromSlash(name)))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	if string(got) != want {
		t.Fatalf("%s = %q, want %q", name, got, want)
	}
}

func assertBareMissing(t *testing.T, barePath, name string) {
	t.Helper()
	tmp := t.TempDir()
	if _, err := git.PlainClone(tmp, false, &git.CloneOptions{
		URL:           "file://" + barePath,
		ReferenceName: plumbing.NewBranchReferenceName("main"),
		SingleBranch:  true,
	}); err != nil {
		t.Fatalf("clone bare for missing %s: %v", name, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, filepath.FromSlash(name))); !os.IsNotExist(err) {
		t.Fatalf("%s exists, stat error: %v", name, err)
	}
}
