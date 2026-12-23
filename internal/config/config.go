package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type RemotePluginConfig struct {
	ID         string `yaml:"id" json:"id"`
	URL        string `yaml:"url" json:"url"`
	Token      string `yaml:"token" json:"token,omitempty"`
	TimeoutSec int    `yaml:"timeout_sec" json:"timeout_sec,omitempty"`
}

type Config struct {
	Server struct {
		Env          string   `yaml:"env"`
		Business     string   `yaml:"listen_business"`
		Admin        string   `yaml:"listen_admin"`
		AdminOrigins []string `yaml:"admin_origins"`
		AdminUI      bool     `yaml:"enable_admin_ui"`
		ShutdownSec  int      `yaml:"graceful_shutdown_sec"`
	} `yaml:"server"`
	Storage struct {
		DSN string `yaml:"dsn"`
	} `yaml:"storage"`
	Secret struct {
		MasterKeyEnv string `yaml:"master_key_env"`
		KeyFile      string `yaml:"key_file"`
	} `yaml:"secret"`
	Catalog struct {
		Dir string `yaml:"dir"`
	} `yaml:"catalog"`
	Plugins struct {
		Dir    string               `yaml:"dir"`
		Remote []RemotePluginConfig `yaml:"remote"`
	} `yaml:"plugins"`
	Limits struct {
		MaxFileMiB       int64 `yaml:"max_file_mib"`
		MaxAudioSec      int   `yaml:"max_audio_sec"`
		WSWriteTimeoutMS int   `yaml:"ws_write_timeout_ms"`
	} `yaml:"limits"`
}

func Defaults() Config {
	var c Config
	c.Server.Env = "development"
	c.Server.Business = "127.0.0.1:8080"
	c.Server.Admin = "127.0.0.1:8081"
	c.Server.AdminUI = true
	c.Server.ShutdownSec = 15
	c.Storage.DSN = "data/gateway.db"
	c.Secret.MasterKeyEnv = "DOLPHIN_MASTER_ENCRYPTION_KEY"
	c.Secret.KeyFile = "data/master.key"
	c.Catalog.Dir = "data/catalog"
	c.Plugins.Dir = "plugins"
	c.Limits.MaxFileMiB = 32
	c.Limits.MaxAudioSec = 600
	c.Limits.WSWriteTimeoutMS = 2000
	return c
}

func Load(path string) (Config, error) {
	c := Defaults()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return c, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err = dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
			return c, err
		}
	}
	if err := resolveEnv(reflect.ValueOf(&c).Elem(), "DOLPHIN"); err != nil {
		return c, err
	}
	return c, c.Validate()
}

func resolveEnv(v reflect.Value, prefix string) error {
	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		tag := field.Tag.Get("yaml")
		if tag == "-" {
			continue
		}
		if tag == "" {
			tag = field.Name
		}
		name := prefix + "_" + strings.ToUpper(tag)
		item := v.Field(i)
		if item.Kind() == reflect.Struct {
			if err := resolveEnv(item, name); err != nil {
				return err
			}
			continue
		}
		raw, ok := os.LookupEnv(name)
		if !ok {
			if item.Kind() != reflect.String {
				continue
			}
			var missing string
			raw = os.Expand(item.String(), func(k string) string {
				val, found := os.LookupEnv(k)
				if !found {
					missing = k
				}
				return val
			})
			if missing != "" {
				return fmt.Errorf("%s references unset variable %s", name, missing)
			}
		}
		switch item.Kind() {
		case reflect.String:
			item.SetString(raw)
		case reflect.Bool:
			b, err := strconv.ParseBool(raw)
			if err != nil {
				return fmt.Errorf("invalid boolean in %s", name)
			}
			item.SetBool(b)
		case reflect.Int, reflect.Int64:
			n, err := strconv.ParseInt(raw, 10, item.Type().Bits())
			if err != nil {
				return fmt.Errorf("invalid integer in %s", name)
			}
			item.SetInt(n)
		}
	}
	return nil
}

func (c Config) Validate() error {
	if c.Server.Env != "production" && c.Server.Env != "development" && c.Server.Env != "test" {
		return errors.New("invalid server.env")
	}
	if c.Server.Business == c.Server.Admin {
		return errors.New("admin and business listeners must be distinct")
	}
	for _, addr := range []string{c.Server.Business, c.Server.Admin} {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return fmt.Errorf("invalid listener %q", addr)
		}
	}
	for _, origin := range c.Server.AdminOrigins {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("admin_origins requires valid http(s) origins")
		}
	}
	if c.Storage.DSN == "" {
		return errors.New("storage.dsn is required")
	}
	if c.Server.ShutdownSec < 1 || c.Limits.MaxFileMiB < 1 || c.Limits.MaxFileMiB > 256 || c.Limits.MaxAudioSec < 1 || c.Limits.WSWriteTimeoutMS < 100 {
		return errors.New("invalid server or media limits")
	}
	for _, rp := range c.Plugins.Remote {
		u, err := url.Parse(rp.URL)
		if rp.ID == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("invalid remote plugin config %q", rp.ID)
		}
	}
	if c.Server.Env == "production" {
		key, err := base64.StdEncoding.DecodeString(os.Getenv(c.Secret.MasterKeyEnv))
		if err != nil || len(key) != 32 {
			return errors.New("production requires a base64-encoded 32-byte master key")
		}
	}
	return nil
}

func (c Config) BrowserOrigins() []string {
	origins := append([]string(nil), c.Server.AdminOrigins...)
	if c.Server.Env != "production" {
		host, port, _ := net.SplitHostPort(c.Server.Admin)
		if host == "" || host == "0.0.0.0" || host == "127.0.0.1" || host == "localhost" || host == "::1" {
			for _, h := range []string{"localhost", "127.0.0.1", "::1"} {
				origins = append(origins, "http://"+net.JoinHostPort(h, port))
			}
		}
	}
	return origins
}
