package workspacefiles

import contract "dockpipe/src/lib/domain/workspacefiles"

const Schema = contract.Schema
const MaxFileBytes = contract.MaxFileBytes
const MaxPageEntries = contract.MaxPageEntries
const MaxPathBytes = contract.MaxPathBytes
const ReadChunkBytes = contract.ReadChunkBytes

var (
	ErrInvalidRequest = contract.ErrInvalidRequest
	ErrOutsideRoot    = contract.ErrOutsideRoot
	ErrNotRegular     = contract.ErrNotRegular
	ErrNotText        = contract.ErrNotText
	ErrChanged        = contract.ErrChanged
	ErrLimit          = contract.ErrLimit
)

type Request = contract.Request
type Entry = contract.Entry
type Result = contract.Result

type FileMetadata = contract.FileMetadata
type ReadRange = contract.ReadRange

type BytePatch = contract.BytePatch
