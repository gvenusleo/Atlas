package desktop

import (
	"context"

	"github.com/gvenusleo/atlas/internal/workspace"
)

const (
	changeLimit  = workspace.ChangeLimit
	diffMaxBytes = workspace.DiffMaxBytes
	refWorktree  = workspace.RefWorktree
	refIndex     = workspace.RefIndex
)

type (
	changeScopeKind = workspace.ChangeScopeKind
	changeScope     = workspace.ChangeScope
	changeKind      = workspace.ChangeKind
	commitSummary   = workspace.CommitSummary
	fileChange      = workspace.FileChange
	changeSet       = workspace.ChangeSet
)

const (
	scopeUncommitted = workspace.ScopeUncommitted
	scopeStaged      = workspace.ScopeStaged
	scopeUnstaged    = workspace.ScopeUnstaged
	scopeBranch      = workspace.ScopeBranch
	scopeCommit      = workspace.ScopeCommit

	changeModified = workspace.ChangeModified
	changeAdded    = workspace.ChangeAdded
	changeDeleted  = workspace.ChangeDeleted
	changeRenamed  = workspace.ChangeRenamed
	changeConflict = workspace.ChangeConflict
)

// loadChanges 委托 workspace.LoadChanges 读取工作区更改。
func loadChanges(cwd string, scope changeScope) changeSet {
	return workspace.LoadChanges(context.Background(), cwd, scope)
}
