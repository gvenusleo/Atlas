package ws

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gvenusleo/atlas/internal/protocol"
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
	FileDir   = workspace.FileDir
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

// ReadWorkspaceTreeRequest 读取 cwd 下目录 rel 的直接子条目；rel 为绝对路径时直接读取。
type ReadWorkspaceTreeRequest struct {
	Cwd string `json:"cwd"`
	Rel string `json:"rel,omitempty"`
}

// ReadWorkspaceTreeResponse 返回排序后的目录条目列表。
type ReadWorkspaceTreeResponse struct {
	Entries []DirEntry `json:"entries"`
}

// SearchWorkspacePathsRequest 在 cwd 中按关键词检索匹配路径。
type SearchWorkspacePathsRequest struct {
	Cwd       string `json:"cwd"`
	Query     string `json:"query"`
	Limit     int    `json:"limit,omitzero"`
	FilesOnly bool   `json:"filesOnly,omitzero"`
}

// SearchWorkspacePathsResponse 返回按匹配度排序的相对路径列表。
type SearchWorkspacePathsResponse struct {
	Paths []string `json:"paths"`
}

// ReadWorkspaceFileRequest 只读读取文件；Rel 为绝对路径时直接读取，否则相对 Cwd 解析。
type ReadWorkspaceFileRequest struct {
	Cwd     string   `json:"cwd"`
	Rel     string   `json:"rel"`
	MaxEdge int      `json:"maxEdge,omitzero"`
	Known   FileStat `json:"known,omitzero"`
}

// ReadWorkspaceFileResponse 是 ReadWorkspaceFile 的响应类型。
type ReadWorkspaceFileResponse = FileContent

// LoadWorkspaceChangesRequest 按范围读取工作目录的 Git 更改列表。
type LoadWorkspaceChangesRequest struct {
	Cwd   string      `json:"cwd"`
	Scope ChangeScope `json:"scope,omitzero"`
}

// LoadWorkspaceChangesResponse 是 LoadWorkspaceChanges 的响应类型。
type LoadWorkspaceChangesResponse = ChangeSet

// ReadWorkspaceDiffRequest 读取单个变更文件的对比数据，支持指纹跳过重传与强制加载大文件。
type ReadWorkspaceDiffRequest struct {
	Cwd              string     `json:"cwd"`
	Change           FileChange `json:"change"`
	Force            bool       `json:"force,omitzero"`
	MaxEdge          int        `json:"maxEdge,omitzero"`
	KnownFingerprint string     `json:"knownFingerprint,omitempty"`
}

// ReadWorkspaceDiffResponse 是 ReadWorkspaceDiff 的响应类型。
type ReadWorkspaceDiffResponse = DiffData

// ListWorkspaceBranchesRequest 枚举工作目录的本地与远程分支，供基准分支切换。
type ListWorkspaceBranchesRequest struct {
	Cwd string `json:"cwd"`
}

// ListWorkspaceBranchesResponse 是 ListWorkspaceBranches 的响应类型。
type ListWorkspaceBranchesResponse = BranchList

// HasWorkspaceReposRequest 探测工作目录是否位于 Git 仓库内或包含子仓库。
type HasWorkspaceReposRequest struct {
	Cwd string `json:"cwd"`
}

// HasWorkspaceReposResponse 返回 Git 仓库探测结果。
type HasWorkspaceReposResponse struct {
	HasRepos bool `json:"hasRepos,omitzero"`
}

var errEmptyWorkspaceCwd = errors.New("工作目录不能为空")

func requireWorkspaceCwd(cwd string) (string, error) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return "", errEmptyWorkspaceCwd
	}
	return cwd, nil
}

func (c *serverConn) acquireWorkspaceSlot(ctx context.Context) (func(), error) {
	select {
	case c.srv.workspaceSem <- struct{}{}:
		return func() { <-c.srv.workspaceSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *serverConn) dispatchWorkspace(
	ctx context.Context, method string, params jsontext.Value,
) (any, error) {
	switch method {
	case methodWorkspaceList:
		return c.handleListWorkspaces(ctx)
	case methodWorkspaceTree:
		return decodeAndCall(params, func(in ReadWorkspaceTreeRequest) (any, error) {
			return c.handleWorkspaceTree(in)
		})
	case methodWorkspaceSearch:
		return decodeAndCall(params, func(in SearchWorkspacePathsRequest) (any, error) {
			cwd, err := requireWorkspaceCwd(in.Cwd)
			if err != nil {
				return nil, err
			}
			paths, err := c.srv.pathCache.Search(ctx, cwd, in.Query, in.Limit, in.FilesOnly)
			if err != nil {
				return nil, err
			}
			return SearchWorkspacePathsResponse{Paths: paths}, nil
		})
	case methodWorkspaceRead:
		return decodeAndCall(params, func(in ReadWorkspaceFileRequest) (any, error) {
			return c.handleWorkspaceRead(ctx, in)
		})
	case methodWorkspaceChanges:
		return decodeAndCall(params, func(in LoadWorkspaceChangesRequest) (any, error) {
			cwd, err := requireWorkspaceCwd(in.Cwd)
			if err != nil {
				return nil, err
			}
			release, err := c.acquireWorkspaceSlot(ctx)
			if err != nil {
				return nil, err
			}
			defer release()
			return workspace.LoadChanges(ctx, cwd, in.Scope), nil
		})
	case methodWorkspaceDiff:
		return decodeAndCall(params, func(in ReadWorkspaceDiffRequest) (any, error) {
			return c.handleWorkspaceDiff(ctx, in)
		})
	case methodWorkspaceBranches:
		return decodeAndCall(params, func(in ListWorkspaceBranchesRequest) (any, error) {
			cwd, err := requireWorkspaceCwd(in.Cwd)
			if err != nil {
				return nil, err
			}
			return workspace.ReadBranches(ctx, cwd)
		})
	case methodWorkspaceHasRepos:
		return decodeAndCall(params, func(in HasWorkspaceReposRequest) (any, error) {
			cwd, err := requireWorkspaceCwd(in.Cwd)
			if err != nil {
				return nil, err
			}
			return HasWorkspaceReposResponse{HasRepos: len(workspace.ScanRepos(cwd, true)) > 0}, nil
		})
	default:
		return nil, fmt.Errorf("%w: %s", protocol.ErrUnsupported, method)
	}
}

func (c *serverConn) handleWorkspaceTree(in ReadWorkspaceTreeRequest) (any, error) {
	dir := strings.TrimSpace(in.Rel)
	if dir == "" {
		cwd, err := requireWorkspaceCwd(in.Cwd)
		if err != nil {
			return nil, err
		}
		dir = cwd
	} else if !filepath.IsAbs(dir) {
		cwd, err := requireWorkspaceCwd(in.Cwd)
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(cwd, dir)
	}
	entries, err := workspace.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	return ReadWorkspaceTreeResponse{Entries: entries}, nil
}

func resolveWorkspaceFilePath(cwd, rel string) (string, error) {
	target := strings.TrimSpace(rel)
	if target == "" {
		return "", errors.New("文件路径不能为空")
	}
	if filepath.IsAbs(target) {
		return target, nil
	}
	base, err := requireWorkspaceCwd(cwd)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, target), nil
}

func (c *serverConn) handleWorkspaceRead(
	ctx context.Context, in ReadWorkspaceFileRequest,
) (any, error) {
	target, err := resolveWorkspaceFilePath(in.Cwd, in.Rel)
	if err != nil {
		return nil, err
	}
	if workspace.IsRaster(target) {
		release, err := c.acquireWorkspaceSlot(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	edge := workspace.ClampImageEdge(in.MaxEdge)
	res := workspace.ReadFile(ctx, target, edge, in.Known)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return res, nil
}

func (c *serverConn) handleWorkspaceDiff(
	ctx context.Context, in ReadWorkspaceDiffRequest,
) (any, error) {
	cwd, err := requireWorkspaceCwd(in.Cwd)
	if err != nil {
		return nil, err
	}
	release, err := c.acquireWorkspaceSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	edge := workspace.ClampImageEdge(in.MaxEdge)
	res := workspace.ReadChange(ctx, cwd, in.Change, in.Force, edge, in.KnownFingerprint)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return res, nil
}

// ReadWorkspaceTree 读取工作目录指定子目录的直接条目。
func (c *Client) ReadWorkspaceTree(
	ctx context.Context, req ReadWorkspaceTreeRequest,
) (ReadWorkspaceTreeResponse, error) {
	var out ReadWorkspaceTreeResponse
	err := c.call(ctx, methodWorkspaceTree, req, &out)
	return out, err
}

// SearchWorkspacePaths 在服务端路径索引中模糊检索工作目录文件。
func (c *Client) SearchWorkspacePaths(
	ctx context.Context, req SearchWorkspacePathsRequest,
) (SearchWorkspacePathsResponse, error) {
	var out SearchWorkspacePathsResponse
	err := c.call(ctx, methodWorkspaceSearch, req, &out)
	return out, err
}

// ReadWorkspaceFile 只读读取工作区文件（支持 mtime/size 跳过重传与图片预缩放）。
func (c *Client) ReadWorkspaceFile(
	ctx context.Context, req ReadWorkspaceFileRequest,
) (ReadWorkspaceFileResponse, error) {
	var out ReadWorkspaceFileResponse
	err := c.call(ctx, methodWorkspaceRead, req, &out)
	return out, err
}

// LoadWorkspaceChanges 读取工作目录在指定比较范围下的 Git 更改列表。
func (c *Client) LoadWorkspaceChanges(
	ctx context.Context, req LoadWorkspaceChangesRequest,
) (LoadWorkspaceChangesResponse, error) {
	var out LoadWorkspaceChangesResponse
	err := c.call(ctx, methodWorkspaceChanges, req, &out)
	return out, err
}

// ReadWorkspaceDiff 读取单个变更文件的对比数据（支持指纹跳过重传与图片预缩放）。
func (c *Client) ReadWorkspaceDiff(
	ctx context.Context, req ReadWorkspaceDiffRequest,
) (ReadWorkspaceDiffResponse, error) {
	var out ReadWorkspaceDiffResponse
	err := c.call(ctx, methodWorkspaceDiff, req, &out)
	return out, err
}

// ListWorkspaceBranches 枚举工作目录的本地与远程分支列表。
func (c *Client) ListWorkspaceBranches(
	ctx context.Context, req ListWorkspaceBranchesRequest,
) (ListWorkspaceBranchesResponse, error) {
	var out ListWorkspaceBranchesResponse
	err := c.call(ctx, methodWorkspaceBranches, req, &out)
	return out, err
}

// HasWorkspaceRepos 探测工作目录是否包含可查看更改的 Git 仓库。
func (c *Client) HasWorkspaceRepos(
	ctx context.Context, req HasWorkspaceReposRequest,
) (HasWorkspaceReposResponse, error) {
	var out HasWorkspaceReposResponse
	err := c.call(ctx, methodWorkspaceHasRepos, req, &out)
	return out, err
}
