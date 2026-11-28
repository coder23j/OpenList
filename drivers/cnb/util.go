package cnb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/OpenListTeam/OpenList/v4/internal/errs"
	"github.com/OpenListTeam/OpenList/v4/pkg/utils"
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
	return fmt.Sprintf("%s/%s/-/git/raw/%s/%s",
		d.Endpoint,
		escapePath(d.Repo),
		escapePath(d.Ref),
		escapePath(strings.TrimPrefix(utils.FixAndCleanPath(filePath), "/")),
	)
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
