//go:build !windows

package application

func workflowHostEnvironment() (map[string]string, error) {
	return map[string]string{"PATH": "/usr/local/bin:/usr/bin:/bin"}, nil
}
