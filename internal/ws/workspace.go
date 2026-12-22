package ws

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"path/filepath"

	"github.com/gvenusleo/atlas/internal/workspace"
)

const (
	methodWorkspaceTree     = "workspace.tree"
	methodWorkspaceSearch   = "workspace.search"
	methodWorkspaceRead     = "workspace.read"
	methodWorkspaceChanges  = "workspace.changes"
	methodWorkspaceDiff     = "workspace.diff"
	methodWorkspaceBranches = "workspace.branches"
	methodWorkspaceHasRepos = "workspace.has_repos"
)

// 将 workspace 数据类型以类型别名暴露给远程客户端，避免移动端直接依赖本地文件系统/Git 实现包。
type (
	DirEntry        = workspace.DirEntry
	FileStat        = workspace.FileStat
	FileKind        = workspace.FileKind
	FileContent     = workspace.FileContent
	BranchKind      = workspace.BranchKind
	BranchOption    = workspace.BranchOption
	BranchList      = workspace.BranchList
	ChangeScopeKind = workspace.ChangeScopeKind
	ChangeScope     = workspace.ChangeScope
	ChangeKind      = workspace.ChangeKind
	CommitSummary   = workspace.CommitSummary
	FileChange      = workspace.FileChange
	ChangeSet       = workspace.ChangeSet
	DiffContentKind = workspace.DiffContentKind
	DiffFlag        = workspace.DiffFlag
	DiffImageData   = workspace.DiffImageData
	DiffData        = workspace.DiffData
)

const (
	FileText  = workspace.FileText
	FileImage = workspace.FileImage
	FilePDF   = workspace.FilePDF
	FileNote  = workspace.FileNote

	BranchLocal    = workspace.BranchLocal
	BranchRemote   = workspace.BranchRemote
	BranchDetached = workspace.BranchDetached

	ScopeUncommitted = workspace.ScopeUncommitted
	ScopeStaged      = workspace.ScopeStaged
	ScopeUnstaged    = workspace.ScopeUnstaged
	ScopeBranch      = workspace.ScopeBranch
	ScopeCommit      = workspace.ScopeCommit

	ChangeModified = workspace.ChangeModified
	ChangeAdded    = workspace.ChangeAdded
	ChangeDeleted  = workspace.ChangeDeleted
	ChangeRenamed  = workspace.ChangeRenamed
	ChangeConflict = workspace.ChangeConflict

	DiffViewText  = workspace.DiffViewText
	DiffViewImage = workspace.DiffViewImage
	DiffViewInfo  = workspace.DiffViewInfo
	DiffViewNote  = workspace.DiffViewNote

	ChangeLimit      = workspace.ChangeLimit
	DefaultImageEdge = workspace.DefaultImageEdge
	RefWorktree      = workspace.RefWorktree
	RefIndex         = workspace.RefIndex
)

// FormatBytes 格式化字节数，透传 workspace.FormatBytes。
func FormatBytes(n int64) string { return workspace.FormatBytes(n) }

// ShortMode 截取 3 位权限位，透传 workspace.ShortMode。
func ShortMode(mode string) string { return workspace.ShortMode(mode) }

// IsMarkdown 报告路径是否为 Markdown 文件。
func IsMarkdown(p string) bool { return workspace.IsMarkdown(p) }

// IsCSV 报告路径是否为 CSV/TSV 文件。
func IsCSV(p string) bool { return workspace.IsCSV(p) }

// IsSVG 报告路径是否为 SVG 文件。
func IsSVG(p string) bool { return workspace.IsSVG(p) }

// IsPDF 报告路径是否为 PDF 文件。
func IsPDF(p string) bool { return workspace.IsPDF(p) }

// WorkspaceTreeRequest 读取 cwd 下相对目录 rel 的直接子条目。
type WorkspaceTreeRequest struct {
	Cwd string `json:"cwd"`
	Rel string `json:"rel,omitempty"`
}

// WorkspaceTreeResponse 返回排序后的目录条目列表。
type WorkspaceTreeResponse struct {
	Entries []DirEntry `json:"entries"`
}

// WorkspaceSearchRequest 在 cwd 中按关键词检索匹配路径。
type WorkspaceSearchRequest struct {
	Cwd       string `json:"cwd"`
	Query     string `json:"query"`
	Limit     int    `json:"limit,omitzero"`
	FilesOnly bool   `json:"filesOnly,omitzero"`
}

// WorkspaceSearchResponse 返回按匹配度排序的相对路径列表。
type WorkspaceSearchResponse struct {
	Paths []string `json:"paths"`
}

// WorkspaceReadRequest 只读读取文件；Rel 为绝对路径时直接读取，否则相对 Cwd 解析。
type WorkspaceReadRequest struct {
	Cwd     string   `json:"cwd"`
	Rel     string   `json:"rel"`
	MaxEdge int      `json:"maxEdge,omitzero"`
	Known   FileStat `json:"known,omitzero"`
}

// WorkspaceChangesRequest 按范围读取工作目录的 Git 更改列表。
type WorkspaceChangesRequest struct {
	Cwd   string      `json:"cwd"`
	Scope ChangeScope `json:"scope,omitzero"`
}

// WorkspaceDiffRequest 读取单个变更文件的对比数据，支持指纹跳过重传与强制加载大文件。
type WorkspaceDiffRequest struct {
	Cwd              string     `json:"cwd"`
	Change           FileChange `json:"change"`
	Force            bool       `json:"force,omitzero"`
	MaxEdge          int        `json:"maxEdge,omitzero"`
	KnownFingerprint string     `json:"knownFingerprint,omitempty"`
}

// WorkspaceBranchesRequest 枚举工作目录的本地与远程分支，供基准分支切换。
type WorkspaceBranchesRequest struct {
	Cwd string `json:"cwd"`
}

// WorkspaceHasReposRequest 探测工作目录是否位于 Git 仓库内或包含子仓库。
type WorkspaceHasReposRequest struct {
	Cwd string `json:"cwd"`
}

// WorkspaceHasReposResponse 返回 Git 仓库探测结果。
type WorkspaceHasReposResponse struct {
	HasRepos bool `json:"hasRepos,omitzero"`
}

func (c *serverConn) dispatchWorkspace(method string, params jsontext.Value) (any, error) {
	switch method {
	case methodWorkspaceList:
		return c.handleListWorkspaces()
	case methodWorkspaceTree:
		return decodeAndCall(params, func(in WorkspaceTreeRequest) (any, error) {
			dir := in.Cwd
			if in.Rel != "" {
				if filepath.IsAbs(in.Rel) {
					dir = in.Rel
				} else {
					dir = filepath.Join(in.Cwd, in.Rel)
				}
			}
			return WorkspaceTreeResponse{Entries: workspace.ReadDir(dir)}, nil
		})
	case methodWorkspaceSearch:
		return decodeAndCall(params, func(in WorkspaceSearchRequest) (any, error) {
			paths, err := c.srv.pathCache.Search(
				c.ctx, in.Cwd, in.Query, in.Limit, in.FilesOnly,
			)
			if err != nil {
				return nil, err
			}
			return WorkspaceSearchResponse{Paths: paths}, nil
		})
	case methodWorkspaceRead:
		return decodeAndCall(params, func(in WorkspaceReadRequest) (any, error) {
			target := in.Rel
			if !filepath.IsAbs(target) {
				target = filepath.Join(in.Cwd, target)
			}
			edge := cmp.Or(in.MaxEdge, workspace.DefaultImageEdge)
			return workspace.ReadFile(c.ctx, target, edge, in.Known), nil
		})
	case methodWorkspaceChanges:
		return decodeAndCall(params, func(in WorkspaceChangesRequest) (any, error) {
			return workspace.LoadChanges(c.ctx, in.Cwd, in.Scope), nil
		})
	case methodWorkspaceDiff:
		return decodeAndCall(params, func(in WorkspaceDiffRequest) (any, error) {
			select {
			case c.srv.diffSem <- struct{}{}:
				defer func() { <-c.srv.diffSem }()
			case <-c.ctx.Done():
				return nil, c.ctx.Err()
			}
			edge := cmp.Or(in.MaxEdge, workspace.DefaultImageEdge)
			return workspace.ReadChange(
				c.ctx, in.Cwd, in.Change, in.Force, edge, in.KnownFingerprint,
			), nil
		})
	case methodWorkspaceBranches:
		return decodeAndCall(params, func(in WorkspaceBranchesRequest) (any, error) {
			return workspace.ReadBranches(c.ctx, in.Cwd)
		})
	default:
		return decodeAndCall(params, func(in WorkspaceHasReposRequest) (any, error) {
			has := len(workspace.ScanRepos(in.Cwd, true)) > 0
			return WorkspaceHasReposResponse{HasRepos: has}, nil
		})
	}
}

// ReadWorkspaceTree 读取工作目录指定子目录的直接条目。
func (c *Client) ReadWorkspaceTree(
	ctx context.Context, req WorkspaceTreeRequest,
) (WorkspaceTreeResponse, error) {
	var out WorkspaceTreeResponse
	err := c.call(ctx, methodWorkspaceTree, req, &out)
	return out, err
}

// SearchWorkspacePaths 在服务端路径索引中模糊检索工作目录文件。
func (c *Client) SearchWorkspacePaths(
	ctx context.Context, req WorkspaceSearchRequest,
) (WorkspaceSearchResponse, error) {
	var out WorkspaceSearchResponse
	err := c.call(ctx, methodWorkspaceSearch, req, &out)
	return out, err
}

// ReadWorkspaceFile 只读读取工作区文件（支持 mtime/size 跳过重传与图片预缩放）。
func (c *Client) ReadWorkspaceFile(
	ctx context.Context, req WorkspaceReadRequest,
) (FileContent, error) {
	var out FileContent
	err := c.call(ctx, methodWorkspaceRead, req, &out)
	return out, err
}

// LoadWorkspaceChanges 读取工作目录在指定比较范围下的 Git 更改列表。
func (c *Client) LoadWorkspaceChanges(
	ctx context.Context, req WorkspaceChangesRequest,
) (ChangeSet, error) {
	var out ChangeSet
	err := c.call(ctx, methodWorkspaceChanges, req, &out)
	return out, err
}

// ReadWorkspaceDiff 读取单个变更文件的对比数据（支持指纹跳过重传与图片预缩放）。
func (c *Client) ReadWorkspaceDiff(
	ctx context.Context, req WorkspaceDiffRequest,
) (DiffData, error) {
	var out DiffData
	err := c.call(ctx, methodWorkspaceDiff, req, &out)
	return out, err
}

// ListWorkspaceBranches 枚举工作目录的本地与远程分支列表。
func (c *Client) ListWorkspaceBranches(
	ctx context.Context, req WorkspaceBranchesRequest,
) (BranchList, error) {
	var out BranchList
	err := c.call(ctx, methodWorkspaceBranches, req, &out)
	return out, err
}

// HasWorkspaceRepos 探测工作目录是否包含可查看更改的 Git 仓库。
func (c *Client) HasWorkspaceRepos(
	ctx context.Context, req WorkspaceHasReposRequest,
) (WorkspaceHasReposResponse, error) {
	var out WorkspaceHasReposResponse
	err := c.call(ctx, methodWorkspaceHasRepos, req, &out)
	return out, err
}
