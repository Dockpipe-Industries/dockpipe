package workspacefiles

// applyFilePatches expects ordered, nonoverlapping ranges validated against
// the wire bounds. Check them against the reviewed file before allocating.
func applyFilePatches(content []byte, patches []BytePatch) ([]byte, error) {
	size := len(content)
	for _, patch := range patches {
		if patch.Offset > len(content) || patch.Delete > len(content)-patch.Offset {
			return nil, ErrInvalidRequest
		}
		size += len(patch.Content) - patch.Delete
	}
	if size > MaxFileBytes {
		return nil, ErrLimit
	}

	result := make([]byte, 0, size)
	start := 0
	for _, patch := range patches {
		result = append(result, content[start:patch.Offset]...)
		result = append(result, patch.Content...)
		start = patch.Offset + patch.Delete
	}
	result = append(result, content[start:]...)

	return result, nil
}
