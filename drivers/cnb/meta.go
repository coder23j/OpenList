package cnb

import (
	"github.com/OpenListTeam/OpenList/v4/internal/driver"
	"github.com/OpenListTeam/OpenList/v4/internal/op"
)

type Addition struct {
	driver.RootPath
	Endpoint string `json:"endpoint" type:"string" default:"https://api.cnb.cool" help:"CNB OpenAPI endpoint"`
	Repo     string `json:"repo" type:"string" required:"true" help:"Repository path in group/repo format, e.g. cnb/tutorial/hello-cnb"`
	Token    string `json:"token" type:"string" help:"CNB access token. Public repositories can be read without a token."`
	Ref      string `json:"ref" type:"string" help:"Branch, tag or commit SHA, defaults to the repository default branch"`
}

var config = driver.Config{
	Name:        "CNB",
	LocalSort:   true,
	DefaultRoot: "/",
	NoUpload:    true,
}

func init() {
	op.RegisterDriver(func() driver.Driver {
		return &Cnb{}
	})
}
