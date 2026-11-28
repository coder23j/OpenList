package cnb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/OpenListTeam/OpenList/v4/drivers/base"
	"github.com/OpenListTeam/OpenList/v4/internal/driver"
	"github.com/OpenListTeam/OpenList/v4/internal/errs"
	"github.com/OpenListTeam/OpenList/v4/internal/model"
	"github.com/OpenListTeam/OpenList/v4/internal/op"
	"github.com/OpenListTeam/OpenList/v4/pkg/utils"
	git "github.com/go-git/go-git/v5"
	gitcfg "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	gitauth "github.com/go-git/go-git/v5/plumbing/transport/http"
	mem "github.com/go-git/go-git/v5/storage/memory"
	"github.com/go-resty/resty/v2"
)

type Cnb struct {
	model.Storage
	Addition
	client    *resty.Client
	writeMu   sync.Mutex
	branchRef plumbing.ReferenceName
}

func (d *Cnb) Config() driver.Config {
	return config
}

func (d *Cnb) GetAddition() driver.Additional {
	return &d.Addition
}

func (d *Cnb) Init(ctx context.Context) error {
	if err := d.initClient(); err != nil {
		return err
	}
	if d.Ref == "" {
		head, err := d.getHead(ctx)
		if err != nil {
			return err
		}
		d.Ref = head.Name
	}
	if _, err := d.getContent(ctx, ""); err != nil {
		return fmt.Errorf("validate repository or ref: %w", err)
	}
	branchRef, err := branchReference(d.Ref)
	if err != nil {
		return fmt.Errorf("writable branch is required: %w", err)
	}
	exists, err := d.branchExists(ctx, d.Ref)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("writable branch %q not found", d.Ref)
	}
	d.branchRef = branchRef
	op.MustSaveDriverStorage(d)
	return nil
}

func (d *Cnb) initClient() error {
	d.Endpoint = strings.TrimRight(strings.TrimSpace(d.Endpoint), "/")
	if d.Endpoint == "" {
		d.Endpoint = "https://api.cnb.cool"
	}
	d.Repo = strings.Trim(strings.TrimSpace(d.Repo), "/")
	d.Token = strings.TrimSpace(d.Token)
	d.Ref = strings.TrimSpace(d.Ref)
	d.RootFolderPath = utils.FixAndCleanPath(d.RootFolderPath)
	if d.Repo == "" || !strings.Contains(d.Repo, "/") {
		return errors.New("repo is required and must be in group/repo format")
	}
	if d.client == nil {
		d.client = base.NewRestyClient()
	}
	d.client.SetBaseURL(d.Endpoint).SetHeader("Accept", "application/json")
	if d.Token != "" {
		d.client.SetHeader("Authorization", "Bearer "+d.Token)
	}
	return nil
}

func (d *Cnb) Drop(ctx context.Context) error {
	return nil
}

func (d *Cnb) List(ctx context.Context, dir model.Obj, args model.ListArgs) ([]model.Obj, error) {
	content, err := d.getContent(ctx, d.relativePath(dir.GetPath()))
	if err != nil {
		return nil, err
	}
	if content.Type != "tree" {
		return nil, errs.NotFolder
	}
	ret := make([]model.Obj, 0, len(content.Entries))
	for _, entry := range content.Entries {
		if entry.Name == ".gitkeep" {
			continue
		}
		ret = append(ret, entry.toModelObj())
	}
	return ret, nil
}

func (d *Cnb) Link(ctx context.Context, file model.Obj, args model.LinkArgs) (*model.Link, error) {
	if file.IsDir() {
		return nil, errs.NotFile
	}
	header := http.Header{}
	header.Set("Accept", "*/*")
	if d.DownloadWithToken && d.Token != "" {
		header.Set("Authorization", "Bearer "+d.Token)
	}
	return &model.Link{
		URL:    d.rawURL(file.GetPath()),
		Header: header,
	}, nil
}

// Put writes a file through a temporary shallow Git clone and pushes the commit.
// This is the same write path used by RESTful2Git: clone, modify, commit, push,
// and remove the temporary worktree.
func (d *Cnb) Put(ctx context.Context, dstDir model.Obj, file model.FileStreamer, up driver.UpdateProgress) (model.Obj, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if d.branchRef == "" {
		return nil, errors.New("writable branch is not initialized")
	}
	repo, worktree, cleanup, err := d.openWriteBranch(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	target := stdpath.Join(d.relativePath(dstDir.GetPath()), file.GetName())
	if err := writeGitFile(ctx, worktree, target, file, up); err != nil {
		return nil, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, err
	}
	if _, err := wt.Add(target); err != nil {
		return nil, err
	}
	if _, err := d.commitAndPush(ctx, repo, wt, fmt.Sprintf("OpenList: upload %s", target)); err != nil {
		return nil, err
	}
	return &model.Object{
		ID:       target,
		Path:     utils.FixAndCleanPath(target),
		Name:     file.GetName(),
		Size:     file.GetSize(),
		Modified: file.ModTime(),
	}, nil
}

func (d *Cnb) MakeDir(ctx context.Context, parentDir model.Obj, dirName string) (model.Obj, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if d.branchRef == "" {
		return nil, errors.New("writable branch is not initialized")
	}
	repo, worktree, cleanup, err := d.openWriteBranch(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	target := stdpath.Join(d.relativePath(parentDir.GetPath()), dirName)
	fullTarget := filepath.Join(worktree, filepath.FromSlash(target))
	if err := os.MkdirAll(fullTarget, 0o755); err != nil {
		return nil, err
	}
	placeholder := filepath.Join(fullTarget, ".gitkeep")
	if err := os.WriteFile(placeholder, nil, 0o644); err != nil {
		return nil, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, err
	}
	if _, err := wt.Add(filepath.ToSlash(filepath.Join(target, ".gitkeep"))); err != nil {
		return nil, err
	}
	if _, err := d.commitAndPush(ctx, repo, wt, fmt.Sprintf("OpenList: mkdir %s", target)); err != nil {
		return nil, err
	}
	return &model.Object{
		ID:       target,
		Path:     utils.FixAndCleanPath(target),
		Name:     dirName,
		IsFolder: true,
	}, nil
}

func (d *Cnb) Remove(ctx context.Context, obj model.Obj) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if d.branchRef == "" {
		return errors.New("writable branch is not initialized")
	}
	repo, worktree, cleanup, err := d.openWriteBranch(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	target := d.relativePath(obj.GetPath())
	if target == "" {
		return errors.New("cannot remove repository root")
	}
	local := filepath.Join(worktree, filepath.FromSlash(target))
	if obj.IsDir() {
		if err := os.RemoveAll(local); err != nil {
			return err
		}
	} else if err := os.Remove(local); err != nil {
		return err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return err
	}
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return err
	}
	_, err = d.commitAndPush(ctx, repo, wt, fmt.Sprintf("OpenList: remove %s", target))
	return err
}

func (d *Cnb) Rename(ctx context.Context, srcObj model.Obj, newName string) (model.Obj, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if d.branchRef == "" {
		return nil, errors.New("writable branch is not initialized")
	}
	repo, worktree, cleanup, err := d.openWriteBranch(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	srcRel := d.relativePath(srcObj.GetPath())
	if srcRel == "" || strings.TrimSpace(newName) == "" {
		return nil, errors.New("invalid rename target")
	}
	dstRel := stdpath.Join(stdpath.Dir(srcRel), newName)
	if err := moveInWorktree(worktree, srcRel, dstRel); err != nil {
		return nil, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, err
	}
	if err := stagePath(wt, worktree, dstRel); err != nil {
		return nil, err
	}
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return nil, err
	}
	if _, err := d.commitAndPush(ctx, repo, wt, fmt.Sprintf("OpenList: rename %s to %s", srcRel, newName)); err != nil {
		return nil, err
	}
	return &model.Object{
		ID:       dstRel,
		Path:     utils.FixAndCleanPath(dstRel),
		Name:     newName,
		Size:     srcObj.GetSize(),
		Modified: srcObj.ModTime(),
		IsFolder: srcObj.IsDir(),
	}, nil
}

func (d *Cnb) Move(ctx context.Context, srcObj, dstDir model.Obj) (model.Obj, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if d.branchRef == "" {
		return nil, errors.New("writable branch is not initialized")
	}
	repo, worktree, cleanup, err := d.openWriteBranch(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	srcRel := d.relativePath(srcObj.GetPath())
	dstRel := stdpath.Join(d.relativePath(dstDir.GetPath()), srcObj.GetName())
	if srcRel == "" || srcRel == dstRel {
		return nil, errors.New("invalid move target")
	}
	if err := moveInWorktree(worktree, srcRel, dstRel); err != nil {
		return nil, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, err
	}
	if err := stagePath(wt, worktree, dstRel); err != nil {
		return nil, err
	}
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return nil, err
	}
	if _, err := d.commitAndPush(ctx, repo, wt, fmt.Sprintf("OpenList: move %s to %s", srcRel, dstRel)); err != nil {
		return nil, err
	}
	return &model.Object{
		ID:       dstRel,
		Path:     utils.FixAndCleanPath(dstRel),
		Name:     srcObj.GetName(),
		Size:     srcObj.GetSize(),
		Modified: srcObj.ModTime(),
		IsFolder: srcObj.IsDir(),
	}, nil
}

func (d *Cnb) Copy(ctx context.Context, srcObj, dstDir model.Obj) (model.Obj, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if d.branchRef == "" {
		return nil, errors.New("writable branch is not initialized")
	}
	repo, worktree, cleanup, err := d.openWriteBranch(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	srcRel := d.relativePath(srcObj.GetPath())
	dstRel := stdpath.Join(d.relativePath(dstDir.GetPath()), srcObj.GetName())
	if srcRel == "" || srcRel == dstRel {
		return nil, errors.New("invalid copy target")
	}
	if err := copyInWorktree(worktree, srcRel, dstRel); err != nil {
		return nil, err
	}
	wt, err := repo.Worktree()
	if err != nil {
		return nil, err
	}
	if err := stagePath(wt, worktree, dstRel); err != nil {
		return nil, err
	}
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return nil, err
	}
	if _, err := d.commitAndPush(ctx, repo, wt, fmt.Sprintf("OpenList: copy %s to %s", srcRel, dstRel)); err != nil {
		return nil, err
	}
	return &model.Object{
		ID:       dstRel,
		Path:     utils.FixAndCleanPath(dstRel),
		Name:     srcObj.GetName(),
		Size:     srcObj.GetSize(),
		Modified: srcObj.ModTime(),
		IsFolder: srcObj.IsDir(),
	}, nil
}

func (d *Cnb) openWriteBranch(ctx context.Context) (*git.Repository, string, func(), error) {
	refs, err := d.listRemoteRefs(ctx)
	if err != nil {
		return nil, "", func() {}, err
	}
	found := false
	for _, ref := range refs {
		if ref.Name() == d.branchRef {
			found = true
			break
		}
	}
	if !found {
		return nil, "", func() {}, errors.New("writable branch not found")
	}

	tmp, err := os.MkdirTemp("", "cnb-restful2git-")
	if err != nil {
		return nil, "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	opts := &git.CloneOptions{
		URL:           d.gitRemoteURL(),
		Auth:          d.gitAuth(),
		Depth:         1,
		ReferenceName: d.branchRef,
		SingleBranch:  true,
		Tags:          git.NoTags,
	}
	repo, err := git.PlainCloneContext(ctx, tmp, false, opts)
	if isShallowUnsupported(err) {
		cleanup()
		tmp, err = os.MkdirTemp("", "cnb-restful2git-")
		if err != nil {
			return nil, "", func() {}, err
		}
		cleanup = func() { _ = os.RemoveAll(tmp) }
		opts.Depth = 0
		repo, err = git.PlainCloneContext(ctx, tmp, false, opts)
	}
	if err != nil {
		cleanup()
		return nil, "", func() {}, err
	}
	return repo, tmp, cleanup, nil
}

func (d *Cnb) commitAndPush(ctx context.Context, repo *git.Repository, wt *git.Worktree, message string) (plumbing.Hash, error) {
	if wt == nil {
		var err error
		wt, err = repo.Worktree()
		if err != nil {
			return plumbing.ZeroHash, err
		}
	}
	author := object.Signature{
		Name:  d.CommitterName,
		Email: d.CommitterEmail,
		When:  time.Now(),
	}
	if author.Name == "" {
		author.Name = "OpenList"
	}
	if author.Email == "" {
		author.Email = "openlist@localhost"
	}
	hash, err := wt.Commit(message, &git.CommitOptions{Author: &author, Committer: &author})
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if err := repo.PushContext(ctx, &git.PushOptions{Auth: d.gitAuth()}); err != nil {
		return plumbing.ZeroHash, err
	}
	return hash, nil
}

func (d *Cnb) listRemoteRefs(ctx context.Context) ([]*plumbing.Reference, error) {
	remote := git.NewRemote(mem.NewStorage(), &gitcfg.RemoteConfig{
		Name: "origin",
		URLs: []string{d.gitRemoteURL()},
	})
	return remote.ListContext(ctx, &git.ListOptions{Auth: d.gitAuth()})
}

func (d *Cnb) gitRemoteURL() string {
	if d.GitURL != "" {
		return strings.TrimRight(d.GitURL, "/")
	}
	return "https://cnb.cool/" + d.Repo + ".git"
}

func (d *Cnb) gitAuth() *gitauth.BasicAuth {
	if d.Token == "" {
		return nil
	}
	return &gitauth.BasicAuth{Username: "cnb", Password: d.Token}
}

var _ driver.Driver = (*Cnb)(nil)
var _ driver.MkdirResult = (*Cnb)(nil)
var _ driver.PutResult = (*Cnb)(nil)
var _ driver.RenameResult = (*Cnb)(nil)
var _ driver.MoveResult = (*Cnb)(nil)
var _ driver.CopyResult = (*Cnb)(nil)
var _ driver.Remove = (*Cnb)(nil)
