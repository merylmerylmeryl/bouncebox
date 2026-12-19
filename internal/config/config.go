// Package config loads config.yaml: the artist list, aliases and S3
// settings. The file is personal and gitignored; config.example.yaml in the
// repo shows the format.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"go.yaml.in/yaml/v3"

	"bouncebox/parser"
)

type Config struct {
	Artists       []string          `yaml:"artists"`
	Variants      []string          `yaml:"variants"` // optional; default "no vox", "no guitar"
	ArtistAliases map[string]string `yaml:"artist_aliases"`
	TitleAliases  []TitleAlias      `yaml:"title_aliases"`
	S3            S3                `yaml:"s3"`
}

type TitleAlias struct {
	Artist string `yaml:"artist"`
	From   string `yaml:"from"`
	To     string `yaml:"to"`
}

// S3 is optional: with no bucket, the daemon parses and converts but
// doesn't upload.
type S3 struct {
	Bucket  string `yaml:"bucket"`
	Region  string `yaml:"region"`
	Profile string `yaml:"profile"` // named profile in ~/.aws/credentials
}

// Load reads and checks the config file. Unknown keys are errors, so a typo
// fails at startup instead of being ignored.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func parse(data []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(c.Artists) == 0 {
		return nil, errors.New("artists: list at least one artist")
	}
	if _, err := c.Parser(); err != nil {
		return nil, err
	}
	if c.S3.Bucket != "" && c.S3.Region == "" {
		return nil, errors.New("s3: region is required when bucket is set")
	}
	return &c, nil
}

// Parser builds the filename parser from the artist list and aliases.
func (c *Config) Parser() (*parser.Parser, error) {
	titles := make([]parser.TitleAlias, len(c.TitleAliases))
	for i, t := range c.TitleAliases {
		titles[i] = parser.TitleAlias{Artist: t.Artist, From: t.From, To: t.To}
	}
	return parser.New(parser.Config{
		Artists:       c.Artists,
		Variants:      c.Variants,
		ArtistAliases: c.ArtistAliases,
		TitleAliases:  titles,
	})
}
