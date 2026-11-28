package cnb

import (
	"time"

	"github.com/OpenListTeam/OpenList/v4/internal/model"
	"github.com/OpenListTeam/OpenList/v4/pkg/utils"
)

var cnbZeroTime = time.Unix(0, 0)

type Head struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
}

type Content struct {
	Type    string      `json:"type"`
	Size    int64       `json:"size"`
	Path    string      `json:"path"`
	Name    string      `json:"name"`
	Sha     string      `json:"sha"`
	Content string      `json:"content"`
	Entries []TreeEntry `json:"entries"`
	LfsSize int64       `json:"lfs_size"`
}

type TreeEntry struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Name string `json:"name"`
	Sha  string `json:"sha"`
}

type ErrorResp struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

func (e TreeEntry) toModelObj() model.Obj {
	return &model.Object{
		ID:       e.Path,
		Path:     utils.FixAndCleanPath(e.Path),
		Name:     e.Name,
		Modified: cnbZeroTime,
		Ctime:    cnbZeroTime,
		IsFolder: e.Type == "tree",
	}
}

func (c *Content) toModelObj() model.Obj {
	size := c.Size
	if c.Type == "lfs" {
		size = c.LfsSize
	}
	return &model.Object{
		ID:       c.Path,
		Path:     utils.FixAndCleanPath(c.Path),
		Name:     c.Name,
		Size:     size,
		Modified: cnbZeroTime,
		Ctime:    cnbZeroTime,
		IsFolder: c.Type == "tree",
	}
}
