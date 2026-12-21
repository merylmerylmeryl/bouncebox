// Package store puts uploads and the catalog in S3.
package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// ErrNotFound is returned by Get when the key doesn't exist.
var ErrNotFound = errors.New("store: not found")

// Store is what the pipeline needs from S3.
type Store interface {
	// PutFile uploads a local file.
	PutFile(ctx context.Context, key, path, contentType string) error
	// Put uploads a small object that changes (the catalog). Readers are
	// told not to cache it.
	Put(ctx context.Context, key string, data []byte, contentType string) error
	// Get returns an object, or ErrNotFound.
	Get(ctx context.Context, key string) ([]byte, error)
	// Delete removes an object for good. Deleting a missing one succeeds.
	Delete(ctx context.Context, key string) error
	// Presign returns a URL that downloads key without credentials until
	// ttl passes. It doesn't contact S3.
	Presign(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// S3 is a Store backed by one bucket.
type S3 struct {
	client *s3.Client
	bucket string
}

// S3Config says which bucket to use and how to sign in.
type S3Config struct {
	Bucket  string
	Region  string
	Profile string // named profile in ~/.aws/credentials; "" uses AWS_PROFILE or the default

	// Endpoint overrides the S3 URL (tests only); it also switches to
	// path-style addressing and needs static credentials.
	Endpoint                     string
	AccessKeyID, SecretAccessKey string
}

// NewS3 loads AWS credentials and returns a Store. It doesn't contact AWS;
// call Check for that.
func NewS3(ctx context.Context, c S3Config) (*S3, error) {
	if c.Bucket == "" || c.Region == "" {
		return nil, errors.New("store: bucket and region are required")
	}
	opts := []func(*config.LoadOptions) error{config.WithRegion(c.Region)}
	if c.Profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(c.Profile))
	}
	if c.AccessKeyID != "" {
		opts = append(opts, config.WithCredentialsProvider(aws.CredentialsProviderFunc(
			func(context.Context) (aws.Credentials, error) {
				return aws.Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey}, nil
			})))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("store: load AWS config: %w", err)
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if c.Endpoint != "" {
			o.BaseEndpoint = aws.String(c.Endpoint)
			o.UsePathStyle = true
		}
	})
	return &S3{client: client, bucket: c.Bucket}, nil
}

// Check confirms the bucket exists and the credentials can reach it.
func (s *S3) Check(ctx context.Context) error {
	if _, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.bucket}); err != nil {
		return fmt.Errorf("store: bucket %s: %w", s.bucket, err)
	}
	return nil
}

func (s *S3) PutFile(ctx context.Context, key, path, contentType string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        &s.bucket,
		Key:           &key,
		Body:          f,
		ContentLength: aws.Int64(fi.Size()),
		ContentType:   &contentType,
	})
	if err != nil {
		return fmt.Errorf("store: put %s: %w", key, err)
	}
	return nil
}

func (s *S3) Put(ctx context.Context, key string, data []byte, contentType string) error {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        &s.bucket,
		Key:           &key,
		Body:          bytes.NewReader(data),
		ContentLength: aws.Int64(int64(len(data))),
		ContentType:   &contentType,
		CacheControl:  aws.String("no-cache"),
	})
	if err != nil {
		return fmt.Errorf("store: put %s: %w", key, err)
	}
	return nil
}

func (s *S3) Get(ctx context.Context, key string) ([]byte, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		var nsk *types.NoSuchKey
		var re *awshttp.ResponseError
		if errors.As(err, &nsk) || errors.As(err, &re) && re.HTTPStatusCode() == http.StatusNotFound {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("store: get %s: %w", key, err)
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}

func (s *S3) Delete(ctx context.Context, key string) error {
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}); err != nil {
		return fmt.Errorf("store: delete %s: %w", key, err)
	}
	return nil
}

func (s *S3) Presign(ctx context.Context, key string, ttl time.Duration) (string, error) {
	req, err := s3.NewPresignClient(s.client).PresignGetObject(ctx,
		&s3.GetObjectInput{Bucket: &s.bucket, Key: &key}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("store: presign %s: %w", key, err)
	}
	return req.URL, nil
}

// Mem is an in-memory Store for tests and dry runs.
type Mem struct {
	mu      sync.Mutex
	Objects map[string]MemObject
	// Fail, if set, can fail a Put, PutFile or Delete by returning an error
	// for its key.
	Fail func(key string) error
}

type MemObject struct {
	Data        []byte
	ContentType string
}

func NewMem() *Mem { return &Mem{Objects: make(map[string]MemObject)} }

func (m *Mem) PutFile(ctx context.Context, key, path, contentType string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return m.Put(ctx, key, data, contentType)
}

func (m *Mem) Put(_ context.Context, key string, data []byte, contentType string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		if err := m.Fail(key); err != nil {
			return err
		}
	}
	m.Objects[key] = MemObject{Data: append([]byte(nil), data...), ContentType: contentType}
	return nil
}

func (m *Mem) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.Objects[key]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), o.Data...), nil
}

func (m *Mem) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		if err := m.Fail(key); err != nil {
			return err
		}
	}
	delete(m.Objects, key)
	return nil
}

func (m *Mem) Presign(_ context.Context, key string, ttl time.Duration) (string, error) {
	return fmt.Sprintf("mem://%s?expires=%s", key, ttl), nil
}

// Keys lists the stored keys, sorted.
func (m *Mem) Keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, 0, len(m.Objects))
	for k := range m.Objects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
