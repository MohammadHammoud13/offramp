package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

type Config struct {
	Direct     []string `json:"direct"`
	VPNFolders []string `json:"vpnFolders"`
	HideMeter  bool     `json:"hideMeter,omitempty"`
}

func (c Config) check(path string) error {
	for _, p := range c.Direct {
		if !filepath.IsAbs(p) {
			return fmt.Errorf("%s: %q is not an absolute path", path, p)
		}
	}
	for _, p := range c.VPNFolders {
		if !filepath.IsAbs(p) {
			return fmt.Errorf(`%s: VPN folder "%s" is not an absolute path`, path, p)
		}
		broad, err := tooBroad(p)
		if err != nil {
			return fmt.Errorf(`%s: VPN folder "%s" cannot be checked: %w`, path, p, err)
		}
		if broad {
			return fmt.Errorf(`%s: VPN folder "%s" is too broad`, path, p)
		}
	}
	return nil
}

func LoadConfig(path string) (Config, error) {
	folders, err := defaultVPNFolders()
	if err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{VPNFolders: folders}, nil
	}
	if err != nil {
		return Config{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	dec.DisallowUnknownFields()
	c := &Config{VPNFolders: folders}
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if c == nil {
		return Config{}, fmt.Errorf("%s: expected an object", path)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Config{}, fmt.Errorf("%s: unexpected data after the object", path)
	}
	if err := c.check(path); err != nil {
		return Config{}, err
	}
	return *c, nil
}

func SaveConfig(path string, c Config) (err error) {
	if err := c.check(path); err != nil {
		return err
	}
	if c.Direct == nil {
		c.Direct = []string{}
	}
	if c.VPNFolders == nil {
		c.VPNFolders = []string{}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "config-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
