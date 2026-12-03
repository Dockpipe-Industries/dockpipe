//go:build !windows

package application

func mcpHostEnvironment() (map[string]string, error) {
	return map[string]string{"PATH": "/usr/local/bin:/usr/bin:/bin"}, nil
}
