package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// qcow2 files start with "QFI\xfb". Everything else with a positive size is
// treated as a raw image; the catalogue only accepts these two formats.
const qcow2Magic = "QFI\xfb"

// DetectImageFormat infers the image format from its header. It avoids calling
// qemu-img so that image registration works even when only the API process is
// available.
func DetectImageFormat(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular file", path)
	}
	if info.Size() == 0 {
		return "", fmt.Errorf("%q is empty", path)
	}
	header := make([]byte, len(qcow2Magic))
	if _, err := io.ReadFull(file, header); err != nil {
		return "", err
	}
	if string(header) == qcow2Magic {
		return "qcow2", nil
	}
	return "raw", nil
}

// ImageSHA256 hashes an image file for integrity checks and deduplication.
func ImageSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// qemuImg is a variable so tests can substitute the external command.
var qemuImg = exec.Command

// createImageFile is the shared implementation behind CreateImage and
// CreateClone. When format is empty the backing image is inspected first.
func createImageFile(root, name string, size uint64, backing, format string) (string, error) {
	if !ValidFileName(name) {
		return "", fmt.Errorf("invalid disk name")
	}
	root, err := directoryPath(root)
	if err != nil {
		return "", err
	}
	// Build the image under a temporary name and publish it without replacing
	// any pre-existing file, even if another request chose the same name.
	temp, err := os.CreateTemp(root, ".disk-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	if err := temp.Close(); err != nil {
		return "", err
	}
	args := []string{"create", "-f", "qcow2"}
	if backing != "" {
		if format == "" {
			info, err := InspectImage(backing, "")
			if err != nil {
				return "", err
			}
			format = info.Format
		}
		switch format {
		case "raw", "qcow", "qcow2":
		default:
			return "", fmt.Errorf("unsupported backing image format %q", format)
		}
		args = append(args, "-b", backing, "-F", format, temp.Name())
	} else {
		if size == 0 {
			return "", fmt.Errorf("disk size must be positive")
		}
		args = append(args, temp.Name(), fmt.Sprintf("%d", size))
	}
	if output, err := qemuImg("qemu-img", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("create disk: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if err := os.Chmod(temp.Name(), 0660); err != nil {
		return "", err
	}
	path := filepath.Join(root, name)
	if err := os.Link(temp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// ResizeImage grows a qcow2 disk to at least size bytes. It never shrinks a
// disk, so an image already larger than the requested minimum is kept as is.
func ResizeImage(path string, size uint64) error {
	if size == 0 {
		return nil
	}
	info, err := inspectImage(path, "")
	if err != nil {
		return err
	}
	if info.Capacity >= size {
		return nil
	}
	output, err := qemuImg("qemu-img", "resize", path, strconv.FormatUint(size, 10)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("resize disk: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// CreateClone creates a qcow2 linked clone. Passing the backing format skips
// an extra qemu-img info call for catalogue images.
func CreateClone(root, name, backing, format string) (string, error) {
	return createImageFile(root, name, 0, backing, format)
}

// CopyImage creates a standalone qcow2 copy of src at dst. It is used for
// "full" clones so the guest no longer depends on the template image.
func CopyImage(src, dst string) error {
	root := filepath.Dir(dst)
	temp, err := os.CreateTemp(root, ".copy-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	defer os.Remove(tempPath)
	output, err := qemuImg("qemu-img", "convert", "-O", "qcow2", src, tempPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("copy image: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if err := os.Chmod(tempPath, 0660); err != nil {
		return err
	}
	if err := os.Link(tempPath, dst); err != nil {
		return err
	}
	return nil
}
