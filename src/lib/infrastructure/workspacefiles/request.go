package workspacefiles

import contract "dockpipe/src/lib/domain/workspacefiles"

const Schema = contract.Schema
const MaxFileBytes = contract.MaxFileBytes
const MaxPageEntries = contract.MaxPageEntries
const MaxPathBytes = contract.MaxPathBytes

var (
	ErrInvalidRequest = contract.ErrInvalidRequest
	ErrOutsideRoot    = contract.ErrOutsideRoot
	ErrNotRegular     = contract.ErrNotRegular
	ErrChanged        = contract.ErrChanged
	ErrLimit          = contract.ErrLimit
)

type Request = contract.Request
type Entry = contract.Entry
type Result = contract.Result
