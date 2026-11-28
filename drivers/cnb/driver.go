package cnb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/OpenListTeam/OpenList/v4/drivers/base"
	"github.com/OpenListTeam/OpenList/v4/internal/driver"
	"github.com/OpenListTeam/OpenList/v4/internal/errs"
	"github.com/OpenListTeam/OpenList/v4/internal/model"
	"github.com/OpenListTeam/OpenList/v4/internal/op"
	"github.com/OpenListTeam/OpenList/v4/pkg/utils"
	"github.com/go-resty/resty/v2"
)

type Cnb struct {
	model.Storage
	Addition
	client *resty.Client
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
	d.client = base.NewRestyClient().
		SetBaseURL(d.Endpoint).
		SetHeader("Accept", "application/json")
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
	if d.Token != "" {
		header.Set("Authorization", "Bearer "+d.Token)
	}
	return &model.Link{
		URL:    d.rawURL(file.GetPath()),
		Header: header,
	}, nil
}

var _ driver.Driver = (*Cnb)(nil)
