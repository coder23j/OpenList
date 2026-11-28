package cnb

import (
	"github.com/OpenListTeam/OpenList/v4/internal/driver"
	"github.com/OpenListTeam/OpenList/v4/internal/op"
)

type Addition struct {
	driver.RootPath
	Endpoint          string `json:"endpoint" type:"string" default:"https://api.cnb.cool" help:"CNB OpenAPI endpoint"`
	Repo              string `json:"repo" type:"string" required:"true" help:"Repository path in group/repo format, e.g. cnb/tutorial/hello-cnb"`
	Token             string `json:"token" type:"string" help:"CNB access token. Public repositories can be read without a token."`
	Ref               string `json:"ref" type:"string" help:"Branch, tag or commit SHA, defaults to the repository default branch"`
	GitURL            string `json:"git_url" type:"string" help:"Git HTTPS repository URL. Defaults to https://cnb.cool/<repo>.git"`
	DownloadWithToken bool   `json:"download_with_token" type:"bool" help:"Send the access token when downloading from cnb.cool; enable for private repositories"`
	CommitterName     string `json:"committer_name" type:"string" help:"Git commit author/committer name"`
	CommitterEmail    string `json:"committer_email" type:"string" help:"Git commit author/committer email"`
}

var config = driver.Config{
	Name:        "CNB",
	LocalSort:   true,
	DefaultRoot: "/",
}

func init() {
	op.RegisterDriver(func() driver.Driver {
		return &Cnb{}
	})
}
