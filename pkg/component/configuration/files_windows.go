package configuration

import (
	"errors"
	"os"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/privatefile"
	"github.com/cloudposse/atmos/pkg/schema"
)

func createSensitiveTempFile(root *os.Root, name string) (*os.File, error) {
	return openSensitiveGeneratedFile(root, name, false)
}

func openGeneratedFile(root *os.Root, file schema.ComponentConfigurationFile, exists bool) (*os.File, error) {
	if !file.Sensitive {
		flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
		if exists {
			flags = os.O_WRONLY
		}
		output, err := root.OpenFile(file.Path, flags, secretMode)
		if err != nil {
			return nil, err
		}
		if err := output.Chmod(secretMode); err != nil {
			return nil, errors.Join(err, output.Close())
		}
		return output, nil
	}

	return openSensitiveGeneratedFile(root, file.Path, exists)
}

// restrictExistingGeneratedFile re-secures an existing sensitive file. Other files keep their ACLs.
func restrictExistingGeneratedFile(root *os.Root, file schema.ComponentConfigurationFile) error {
	if !file.Sensitive {
		return nil
	}
	output, err := openSensitiveGeneratedFile(root, file.Path, true)
	if err != nil {
		return err
	}
	return output.Close()
}

func openSensitiveGeneratedFile(root *os.Root, path string, exists bool) (*os.File, error) {
	file, err := privatefile.Open(root, path, exists)
	if errors.Is(err, privatefile.ErrAccess) {
		return nil, errors.Join(errUtils.ErrPluginInvalidConfig, err)
	}
	return file, err
}
