// Package ecr implements registry.Provider for Amazon ECR. Registry calls go
// through the OCI v2 API using a short-lived token from GetAuthorizationToken.
package ecr

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ecr"

	"github.com/kubely/kubely/internal/provider/registry"
	"github.com/kubely/kubely/internal/provider/registry/registryv2"
)

func init() { registry.Register("ecr", New) }

type Config struct {
	// Registry host, e.g. 123456789012.dkr.ecr.us-east-1.amazonaws.com
	Registry string `json:"registry"`
	// Static IAM credentials. Leave empty to use the server's default AWS
	// credential chain (env, IRSA, instance profile).
	AccessKeyID     string `json:"accessKeyId,omitempty"`
	SecretAccessKey string `json:"secretAccessKey,omitempty"`
}

var hostRe = regexp.MustCompile(`^(\d{12})\.dkr\.ecr\.([a-z0-9-]+)\.amazonaws\.com(\.cn)?$`)

type ECR struct {
	*registryv2.Client
	api *ecr.Client

	mu        sync.Mutex
	user, pw  string
	expiresAt time.Time
}

func New(raw json.RawMessage) (registry.Provider, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("ecr: bad config: %w", err)
	}
	m := hostRe.FindStringSubmatch(c.Registry)
	if m == nil {
		return nil, fmt.Errorf("ecr: registry must look like <account>.dkr.ecr.<region>.amazonaws.com, got %q", c.Registry)
	}
	if (c.AccessKeyID == "") != (c.SecretAccessKey == "") {
		return nil, errors.New("ecr: set both accessKeyId and secretAccessKey, or neither")
	}
	opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(m[2])}
	if c.AccessKeyID != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(c.AccessKeyID, c.SecretAccessKey, "")))
	}
	ac, err := awsconfig.LoadDefaultConfig(context.Background(), opts...)
	if err != nil {
		return nil, fmt.Errorf("ecr: aws config: %w", err)
	}
	e := &ECR{api: ecr.NewFromConfig(ac)}
	e.Client, err = registryv2.NewClient("ecr", c.Registry, e.token)
	return e, err
}

// token returns cached basic credentials, refreshing 10 minutes before expiry (tokens last 12h).
func (e *ECR) token(ctx context.Context) (string, string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.user != "" && time.Until(e.expiresAt) > 10*time.Minute {
		return e.user, e.pw, nil
	}
	out, err := e.api.GetAuthorizationToken(ctx, &ecr.GetAuthorizationTokenInput{})
	if err != nil {
		return "", "", fmt.Errorf("ecr: get token: %w", err)
	}
	if len(out.AuthorizationData) == 0 {
		return "", "", errors.New("ecr: no authorization data")
	}
	d := out.AuthorizationData[0]
	raw, err := base64.StdEncoding.DecodeString(aws.ToString(d.AuthorizationToken))
	if err != nil {
		return "", "", fmt.Errorf("ecr: decode token: %w", err)
	}
	user, pw, ok := strings.Cut(string(raw), ":")
	if !ok {
		return "", "", errors.New("ecr: malformed token")
	}
	e.user, e.pw = user, pw
	e.expiresAt = aws.ToTime(d.ExpiresAt)
	return user, pw, nil
}

func (e *ECR) Name() string { return "ecr" }

// ListRepositories uses the ECR API since ECR has no v2 catalog.
func (e *ECR) ListRepositories(ctx context.Context, project string) ([]registry.Repository, error) {
	out := []registry.Repository{}
	p := ecr.NewDescribeRepositoriesPaginator(e.api, &ecr.DescribeRepositoriesInput{})
	for p.HasMorePages() && len(out) < 1000 {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("ecr: %w", err)
		}
		for _, r := range page.Repositories {
			n := aws.ToString(r.RepositoryName)
			if project == "" || strings.HasPrefix(n, project+"/") {
				out = append(out, registry.Repository{Name: n})
			}
		}
	}
	return out, nil
}
