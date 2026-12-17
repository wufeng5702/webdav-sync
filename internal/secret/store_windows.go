//go:build windows

package secret

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func secretFile(baseDir, name string) string {
	return filepath.Join(baseDir, "secrets", name+".enc")
}

// protect encrypts bytes with Windows DPAPI bound to the current user.
func protect(data []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(data))}
	if len(data) > 0 {
		in.Data = &data[0]
	}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, 0, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(out.Data))))
	result := make([]byte, out.Size)
	copy(result, unsafe.Slice(out.Data, int(out.Size)))
	return result, nil
}

// unprotect reverses protect for blobs created by this user.
func unprotect(blob []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(blob))}
	if len(blob) > 0 {
		in.Data = &blob[0]
	}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, 0, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(out.Data))))
	result := make([]byte, out.Size)
	copy(result, unsafe.Slice(out.Data, int(out.Size)))
	return result, nil
}

func decodeUTF16LE(data []byte) string {
	if len(data)%2 != 0 {
		return string(data)
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[i*2:])
	}
	return string(utf16.Decode(units))
}

// Store saves plain for name as a DPAPI-protected file under baseDir/secrets.
func Store(baseDir, name string, plain []byte) error {
	blob, err := protect(plain)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(baseDir, "secrets"), 0o700); err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(blob)
	return os.WriteFile(secretFile(baseDir, name), []byte(encoded), 0o600)
}

// Load reads a DPAPI-protected password. Legacy files from the PowerShell
// version are hex encoded DPAPI blobs protecting UTF-16LE text; current files
// are base64 encoded blobs of UTF-8.
func Load(baseDir, name string) ([]byte, error) {
	file := secretFile(baseDir, name)
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(data))

	legacy := false
	blob, err := hex.DecodeString(text)
	if err == nil && len(text)%2 == 0 {
		legacy = true
	} else {
		blob, err = base64.StdEncoding.DecodeString(text)
		if err != nil {
			return nil, fmt.Errorf("unrecognized password file format: %s", file)
		}
	}

	plain, err := unprotect(blob)
	if err != nil {
		return nil, err
	}
	if legacy {
		return []byte(decodeUTF16LE(plain)), nil
	}
	return plain, nil
}
