package ws

import (
	"context"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/workspace"
)

func populateSessionProjects(ctx context.Context, infos []protocol.SessionInfo) {
	sources := make([]workspace.ProjectSource, len(infos))
	for i, info := range infos {
		sources[i].Cwd = info.Cwd
	}
	projects, _ := workspace.ResolveSessionProjects(ctx, sources)
	for i, p := range projects {
		infos[i].ProjectKey, infos[i].ProjectName = p.Key, p.Name
		infos[i].ProjectCwd, infos[i].Branch = p.Cwd, p.Branch
	}
}
