package cnb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"

	"github.com/OpenListTeam/OpenList/v4/internal/driver"
	"github.com/OpenListTeam/OpenList/v4/internal/errs"
	"github.com/OpenListTeam/OpenList/v4/internal/model"
	"github.com/OpenListTeam/OpenList/v4/pkg/utils"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-resty/resty/v2"
)

func (d *Cnb) relativePath(full string) string {
	return strings.TrimPrefix(utils.FixAndCleanPath(full), "/")
}

func (d *Cnb) contentsPath(relPath string) string {
	path := fmt.Sprintf("/%s/-/git/contents", escapePath(d.Repo))
	if relPath != "" {
		path += "/" + escapePath(relPath)
	}
	return path
}

func (d *Cnb) rawURL(filePath string) string {
	return fmt.Sprintf("%s/-/git/raw/%s/%s",
		d.webURL(),
		escapePath(d.Ref),
		escapePath(strings.TrimPrefix(utils.FixAndCleanPath(filePath), "/")),
	)
}

func (d *Cnb) webURL() string {
	base := strings.TrimRight(strings.TrimSpace(d.GitURL), "/")
	base = strings.TrimSuffix(base, ".git")
	if base != "" {
		return base
	}
	return "https://cnb.cool/" + strings.Trim(d.Repo, "/")
}

func (d *Cnb) getHead(ctx context.Context) (*Head, error) {
	res, err := d.client.R().
		SetContext(ctx).
		Get(fmt.Sprintf("/%s/-/git/head", escapePath(d.Repo)))
	if err != nil {
		return nil, err
	}
	if res.IsError() {
		return nil, toErr(res)
	}
	var head Head
	if err := utils.Json.Unmarshal(res.Body(), &head); err != nil {
		return nil, err
	}
	if head.Name == "" {
		return nil, fmt.Errorf("failed to get default branch")
	}
	return &head, nil
}

func (d *Cnb) getContent(ctx context.Context, relPath string) (*Content, error) {
	req := d.client.R().
		SetContext(ctx).
		SetQueryParam("ref", d.Ref)
	res, err := req.Get(d.contentsPath(relPath))
	if err != nil {
		return nil, err
	}
	if res.IsError() {
		return nil, toErr(res)
	}
	var content Content
	if err := utils.Json.Unmarshal(res.Body(), &content); err != nil {
		return nil, err
	}
	if content.Type == "" {
		return nil, errors.New("invalid response")
	}
	return &content, nil
}

func toErr(res *resty.Response) error {
	if res.StatusCode() == http.StatusNotFound {
		return errs.ObjectNotFound
	}
	var errResp ErrorResp
	if err := utils.Json.Unmarshal(res.Body(), &errResp); err == nil && errResp.ErrMsg != "" {
		return fmt.Errorf("%s: %s", res.Status(), errResp.ErrMsg)
	}
	return fmt.Errorf("%s", res.Status())
}

func escapePath(p string) string {
	p = strings.Trim(p, "/")
	if p == "" {
		return ""
	}
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func isShallowUnsupported(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unsupported capability: shallow")
}

func branchReference(branch string) (plumbing.ReferenceName, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" || strings.HasPrefix(branch, "refs/") || isFullSHA(branch) {
		return "", errors.New("a branch name is required")
	}
	ref := plumbing.NewBranchReferenceName(branch)
	if err := ref.Validate(); err != nil {
		return "", err
	}
	return ref, nil
}

func isFullSHA(ref string) bool {
	if len(ref) != 40 {
		return false
	}
	for _, r := range ref {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func (d *Cnb) branchExists(ctx context.Context, branch string) (bool, error) {
	res, err := d.client.R().
		SetContext(ctx).
		Get(fmt.Sprintf("/%s/-/git/branches/%s", escapePath(d.Repo), escapePath(branch)))
	if err != nil {
		return false, err
	}
	switch res.StatusCode() {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, toErr(res)
	}
}

func writeGitFile(ctx context.Context, worktree, target string, file model.FileStreamer, up driver.UpdateProgress) error {
	fullPath := filepath.Join(worktree, filepath.FromSlash(target))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return err
	}
	out, err := os.Create(fullPath)
	if err != nil {
		return err
	}
	defer out.Close()
	return utils.CopyWithCtx(ctx, out, file, file.GetSize(), up)
}

func moveInWorktree(worktree, srcRel, dstRel string) error {
	src := filepath.Join(worktree, filepath.FromSlash(srcRel))
	dst := filepath.Join(worktree, filepath.FromSlash(dstRel))
	if !strings.HasPrefix(filepath.Clean(src)+string(filepath.Separator), filepath.Clean(worktree)+string(filepath.Separator)) ||
		!strings.HasPrefix(filepath.Clean(dst)+string(filepath.Separator), filepath.Clean(worktree)+string(filepath.Separator)) {
		return errors.New("path escapes temporary worktree")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func copyInWorktree(worktree, srcRel, dstRel string) error {
	src := filepath.Join(worktree, filepath.FromSlash(srcRel))
	dst := filepath.Join(worktree, filepath.FromSlash(dstRel))
	if !strings.HasPrefix(filepath.Clean(src)+string(filepath.Separator), filepath.Clean(worktree)+string(filepath.Separator)) ||
		!strings.HasPrefix(filepath.Clean(dst)+string(filepath.Separator), filepath.Clean(worktree)+string(filepath.Separator)) {
		return errors.New("path escapes temporary worktree")
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if info.IsDir() {
		return copyTree(src, dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func copyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := copyTree(srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		in, err := os.Open(srcPath)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		in.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func stagePath(wt *git.Worktree, worktree, rel string) error {
	full := filepath.Join(worktree, filepath.FromSlash(rel))
	info, err := os.Stat(full)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		_, err = wt.Add(filepath.ToSlash(rel))
		return err
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		child := filepath.ToSlash(stdpath.Join(rel, entry.Name()))
		if err := stagePath(wt, worktree, child); err != nil {
			return err
		}
	}
	return nil
}
