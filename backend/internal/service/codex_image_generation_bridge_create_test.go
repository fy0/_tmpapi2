package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type codexImagePolicyAccountRepoStub struct {
	AccountRepository
	accounts map[int64]*Account
	byCRSID  map[string]*Account
	nextID   int64
}

func newCodexImagePolicyAccountRepoStub(existing ...*Account) *codexImagePolicyAccountRepoStub {
	repo := &codexImagePolicyAccountRepoStub{
		accounts: make(map[int64]*Account),
		byCRSID:  make(map[string]*Account),
	}
	for _, acc := range existing {
		if acc == nil {
			continue
		}
		if acc.ID == 0 {
			repo.nextID++
			acc.ID = repo.nextID
		} else if acc.ID > repo.nextID {
			repo.nextID = acc.ID
		}
		repo.accounts[acc.ID] = acc
		if crsID, _ := acc.Extra["crs_account_id"].(string); crsID != "" {
			repo.byCRSID[crsID] = acc
		}
	}
	return repo
}

func (r *codexImagePolicyAccountRepoStub) Create(_ context.Context, account *Account) error {
	r.nextID++
	account.ID = r.nextID
	r.accounts[account.ID] = account
	if crsID, _ := account.Extra["crs_account_id"].(string); crsID != "" {
		r.byCRSID[crsID] = account
	}
	return nil
}

func (r *codexImagePolicyAccountRepoStub) CreateWithAccountGroups(ctx context.Context, account *Account, groups []AccountGroup) error {
	if err := r.Create(ctx, account); err != nil {
		return err
	}
	account.AccountGroups = append([]AccountGroup(nil), groups...)
	return nil
}

func (r *codexImagePolicyAccountRepoStub) GetByID(_ context.Context, id int64) (*Account, error) {
	return r.accounts[id], nil
}

func (r *codexImagePolicyAccountRepoStub) Update(_ context.Context, account *Account) error {
	r.accounts[account.ID] = account
	if crsID, _ := account.Extra["crs_account_id"].(string); crsID != "" {
		r.byCRSID[crsID] = account
	}
	return nil
}

func (r *codexImagePolicyAccountRepoStub) GetByCRSAccountID(_ context.Context, crsID string) (*Account, error) {
	return r.byCRSID[crsID], nil
}

func (r *codexImagePolicyAccountRepoStub) ListShadowsByParent(_ context.Context, _ int64) ([]*Account, error) {
	return nil, nil
}

func (r *codexImagePolicyAccountRepoStub) FindByExtraField(_ context.Context, _ string, _ any) ([]Account, error) {
	return nil, nil
}

func TestPrepareCodexImageGenerationExplicitToolPolicyExtraForCreate(t *testing.T) {
	tests := []struct {
		name             string
		platform         string
		accountType      string
		extra            map[string]any
		wantRawPolicy    any
		wantHasPolicyKey bool
		wantEffective    string
		wantBridge       *bool
		wantKeepOtherKey bool
	}{
		{
			name:             "OpenAI APIKey nil extra defaults to strip",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            nil,
			wantRawPolicy:    codexImageGenerationExplicitToolPolicyStrip,
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyStrip,
		},
		{
			name:             "OpenAI APIKey empty extra defaults to strip without mutating caller map",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{},
			wantRawPolicy:    codexImageGenerationExplicitToolPolicyStrip,
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyStrip,
		},
		{
			name:             "OpenAI APIKey preserves unrelated extra keys and defaults to strip",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{"openai_passthrough": true},
			wantRawPolicy:    codexImageGenerationExplicitToolPolicyStrip,
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyStrip,
			wantKeepOtherKey: true,
		},
		{
			name:             "OpenAI APIKey blank policy defaults to strip",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{featureKeyCodexImageGenerationExplicitToolPolicy: "   "},
			wantRawPolicy:    codexImageGenerationExplicitToolPolicyStrip,
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyStrip,
		},
		{
			name:             "OpenAI APIKey nil policy value defaults to strip",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{featureKeyCodexImageGenerationExplicitToolPolicy: nil},
			wantRawPolicy:    codexImageGenerationExplicitToolPolicyStrip,
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyStrip,
		},
		{
			name:             "OpenAI APIKey preserves explicit allow",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{featureKeyCodexImageGenerationExplicitToolPolicy: codexImageGenerationExplicitToolPolicyAllow},
			wantRawPolicy:    codexImageGenerationExplicitToolPolicyAllow,
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
		},
		{
			name:             "OpenAI APIKey preserves explicit preserve value",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{featureKeyCodexImageGenerationExplicitToolPolicy: "preserve"},
			wantRawPolicy:    "preserve",
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
		},
		{
			name:             "OpenAI APIKey preserves explicit passthrough value",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{featureKeyCodexImageGenerationExplicitToolPolicy: "passthrough"},
			wantRawPolicy:    "passthrough",
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
		},
		{
			name:             "OpenAI APIKey preserves explicit strip alias remove",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{featureKeyCodexImageGenerationExplicitToolPolicy: "remove"},
			wantRawPolicy:    "remove",
			wantHasPolicyKey: true,
			wantEffective:    codexImageGenerationExplicitToolPolicyStrip,
		},
		{
			name:        "OpenAI APIKey respects nested explicit policy",
			platform:    PlatformOpenAI,
			accountType: AccountTypeAPIKey,
			extra: map[string]any{
				PlatformOpenAI: map[string]any{
					featureKeyCodexImageGenerationExplicitToolPolicy: codexImageGenerationExplicitToolPolicyAllow,
				},
			},
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
		},
		{
			name:             "OpenAI APIKey respects explicit bridge true override",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{featureKeyCodexImageGenerationBridge: true},
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
			wantBridge:       boolOverridePtr(true),
		},
		{
			name:             "OpenAI APIKey respects explicit bridge false override",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{featureKeyCodexImageGenerationBridge: false},
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
			wantBridge:       boolOverridePtr(false),
		},
		{
			name:             "OpenAI APIKey respects legacy bridge_enabled override",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeAPIKey,
			extra:            map[string]any{"codex_image_generation_bridge_enabled": true},
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
			wantBridge:       boolOverridePtr(true),
		},
		{
			name:        "OpenAI APIKey respects nested bridge override",
			platform:    PlatformOpenAI,
			accountType: AccountTypeAPIKey,
			extra: map[string]any{
				PlatformOpenAI: map[string]any{featureKeyCodexImageGenerationBridge: false},
			},
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
			wantBridge:       boolOverridePtr(false),
		},
		{
			name:             "OpenAI OAuth remains unchanged",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeOAuth,
			extra:            nil,
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
		},
		{
			name:             "OpenAI SetupToken remains unchanged",
			platform:         PlatformOpenAI,
			accountType:      AccountTypeSetupToken,
			extra:            nil,
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
		},
		{
			name:             "Anthropic APIKey remains unchanged",
			platform:         PlatformAnthropic,
			accountType:      AccountTypeAPIKey,
			extra:            nil,
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
		},
		{
			name:             "Grok APIKey remains unchanged",
			platform:         PlatformGrok,
			accountType:      AccountTypeAPIKey,
			extra:            nil,
			wantHasPolicyKey: false,
			wantEffective:    codexImageGenerationExplicitToolPolicyAllow,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hadInputKey := false
			if tt.extra != nil {
				_, hadInputKey = tt.extra[featureKeyCodexImageGenerationExplicitToolPolicy]
			}

			got := prepareCodexImageGenerationExplicitToolPolicyExtraForCreate(tt.platform, tt.accountType, tt.extra)

			if tt.extra != nil && !hadInputKey {
				_, mutated := tt.extra[featureKeyCodexImageGenerationExplicitToolPolicy]
				require.False(t, mutated, "caller extra map must not be mutated")
			}

			if tt.wantHasPolicyKey {
				require.Contains(t, got, featureKeyCodexImageGenerationExplicitToolPolicy)
				require.Equal(t, tt.wantRawPolicy, got[featureKeyCodexImageGenerationExplicitToolPolicy])
			} else {
				require.NotContains(t, got, featureKeyCodexImageGenerationExplicitToolPolicy)
			}
			if tt.wantKeepOtherKey {
				require.Equal(t, true, got["openai_passthrough"])
			}

			acc := &Account{Platform: tt.platform, Type: tt.accountType, Extra: got}
			require.Equal(t, tt.wantEffective, acc.CodexImageGenerationExplicitToolPolicy())
			require.Equal(t, tt.wantBridge, acc.CodexImageGenerationBridgeOverride())
		})
	}
}

func TestAdminServiceCreateAccountCodexImageGenerationExplicitToolPolicyDefault(t *testing.T) {
	t.Run("OpenAI APIKey defaults to strip on create", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		svc := &adminServiceImpl{accountRepo: repo}

		account, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
			Name:                 "openai-relay",
			Platform:             PlatformOpenAI,
			Type:                 AccountTypeAPIKey,
			Credentials:          map[string]any{"api_key": "sk-test", "base_url": "https://relay.example.com/v1"},
			SkipDefaultGroupBind: true,
		})

		require.NoError(t, err)
		require.Equal(t, codexImageGenerationExplicitToolPolicyStrip, account.Extra[featureKeyCodexImageGenerationExplicitToolPolicy])
		require.Equal(t, codexImageGenerationExplicitToolPolicyStrip, account.CodexImageGenerationExplicitToolPolicy())
	})

	t.Run("OpenAI APIKey preserves explicit allow override on create", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		svc := &adminServiceImpl{accountRepo: repo}

		account, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
			Name:                 "openai-allow",
			Platform:             PlatformOpenAI,
			Type:                 AccountTypeAPIKey,
			Credentials:          map[string]any{"api_key": "sk-test"},
			Extra:                map[string]any{featureKeyCodexImageGenerationExplicitToolPolicy: codexImageGenerationExplicitToolPolicyAllow},
			SkipDefaultGroupBind: true,
		})

		require.NoError(t, err)
		require.Equal(t, codexImageGenerationExplicitToolPolicyAllow, account.Extra[featureKeyCodexImageGenerationExplicitToolPolicy])
		require.Equal(t, codexImageGenerationExplicitToolPolicyAllow, account.CodexImageGenerationExplicitToolPolicy())
	})

	t.Run("OpenAI APIKey preserves explicit bridge override on create", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		svc := &adminServiceImpl{accountRepo: repo}

		account, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
			Name:                 "openai-bridge-on",
			Platform:             PlatformOpenAI,
			Type:                 AccountTypeAPIKey,
			Credentials:          map[string]any{"api_key": "sk-test"},
			Extra:                map[string]any{featureKeyCodexImageGenerationBridge: true},
			SkipDefaultGroupBind: true,
		})

		require.NoError(t, err)
		require.NotContains(t, account.Extra, featureKeyCodexImageGenerationExplicitToolPolicy)
		require.Equal(t, codexImageGenerationExplicitToolPolicyAllow, account.CodexImageGenerationExplicitToolPolicy())
		require.Equal(t, boolOverridePtr(true), account.CodexImageGenerationBridgeOverride())
	})

	t.Run("OpenAI OAuth does not default to strip on create", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		svc := &adminServiceImpl{accountRepo: repo}

		account, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
			Name:                 "openai-oauth",
			Platform:             PlatformOpenAI,
			Type:                 AccountTypeOAuth,
			Credentials:          map[string]any{"access_token": "oauth-token"},
			SkipDefaultGroupBind: true,
		})

		require.NoError(t, err)
		require.NotContains(t, account.Extra, featureKeyCodexImageGenerationExplicitToolPolicy)
		require.Equal(t, codexImageGenerationExplicitToolPolicyAllow, account.CodexImageGenerationExplicitToolPolicy())
	})

	t.Run("non-OpenAI APIKey does not default to strip on create", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		svc := &adminServiceImpl{accountRepo: repo}

		account, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
			Name:                 "anthropic-relay",
			Platform:             PlatformAnthropic,
			Type:                 AccountTypeAPIKey,
			Credentials:          map[string]any{"api_key": "sk-ant"},
			SkipDefaultGroupBind: true,
		})

		require.NoError(t, err)
		require.NotContains(t, account.Extra, featureKeyCodexImageGenerationExplicitToolPolicy)
	})

	t.Run("UpdateAccount can clear strip policy back to inherit without re-injecting strip", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		svc := &adminServiceImpl{accountRepo: repo}

		created, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
			Name:                 "openai-relay",
			Platform:             PlatformOpenAI,
			Type:                 AccountTypeAPIKey,
			Credentials:          map[string]any{"api_key": "sk-test"},
			SkipDefaultGroupBind: true,
		})
		require.NoError(t, err)
		require.Equal(t, codexImageGenerationExplicitToolPolicyStrip, created.Extra[featureKeyCodexImageGenerationExplicitToolPolicy])

		updated, err := svc.UpdateAccount(context.Background(), created.ID, &UpdateAccountInput{
			Extra: map[string]any{},
		})
		require.NoError(t, err)
		require.NotContains(t, updated.Extra, featureKeyCodexImageGenerationExplicitToolPolicy)
		require.Equal(t, codexImageGenerationExplicitToolPolicyAllow, updated.CodexImageGenerationExplicitToolPolicy())
	})

	t.Run("DuplicateAccount preserves source image policy without silently flipping inherit to strip", func(t *testing.T) {
		ctx := context.Background()
		inheritSource := &Account{
			ID:          10,
			Name:        "openai-inherit",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": "sk-inherit"},
			Extra:       map[string]any{},
		}
		stripSource := &Account{
			ID:          11,
			Name:        "openai-strip",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": "sk-strip"},
			Extra: map[string]any{
				featureKeyCodexImageGenerationExplicitToolPolicy: codexImageGenerationExplicitToolPolicyStrip,
			},
		}
		repo := newCodexImagePolicyAccountRepoStub(inheritSource, stripSource)
		svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}

		inheritCopy, err := svc.DuplicateAccount(ctx, inheritSource.ID, "admin:1", "")
		require.NoError(t, err)
		require.NotContains(t, inheritCopy.Extra, featureKeyCodexImageGenerationExplicitToolPolicy)
		require.Equal(t, codexImageGenerationExplicitToolPolicyAllow, inheritCopy.CodexImageGenerationExplicitToolPolicy())

		stripCopy, err := svc.DuplicateAccount(ctx, stripSource.ID, "admin:1", "")
		require.NoError(t, err)
		require.Equal(t, codexImageGenerationExplicitToolPolicyStrip, stripCopy.Extra[featureKeyCodexImageGenerationExplicitToolPolicy])
		require.Equal(t, codexImageGenerationExplicitToolPolicyStrip, stripCopy.CodexImageGenerationExplicitToolPolicy())
	})
}

func TestAccountServiceCreateCodexImageGenerationExplicitToolPolicyDefault(t *testing.T) {
	ctx := context.Background()
	repo := newCodexImagePolicyAccountRepoStub()
	svc := NewAccountService(repo, nil, nil)

	createdAPIKey, err := svc.Create(ctx, CreateAccountRequest{
		Name:        "openai-apikey",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test"},
	})
	require.NoError(t, err)
	require.Equal(t, codexImageGenerationExplicitToolPolicyStrip, createdAPIKey.Extra[featureKeyCodexImageGenerationExplicitToolPolicy])

	createdAllowed, err := svc.Create(ctx, CreateAccountRequest{
		Name:        "openai-apikey-allow",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test"},
		Extra:       map[string]any{featureKeyCodexImageGenerationExplicitToolPolicy: "preserve"},
	})
	require.NoError(t, err)
	require.Equal(t, "preserve", createdAllowed.Extra[featureKeyCodexImageGenerationExplicitToolPolicy])
	require.Equal(t, codexImageGenerationExplicitToolPolicyAllow, createdAllowed.CodexImageGenerationExplicitToolPolicy())

	createdOAuth, err := svc.Create(ctx, CreateAccountRequest{
		Name:        "openai-oauth",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "oauth-token"},
	})
	require.NoError(t, err)
	require.NotContains(t, createdOAuth.Extra, featureKeyCodexImageGenerationExplicitToolPolicy)
}

func TestCRSSyncOpenAIAPIKeyCodexImageGenerationExplicitToolPolicyDefault(t *testing.T) {
	runSync := func(t *testing.T, repo *codexImagePolicyAccountRepoStub, collection string, creds, sourceExtra map[string]any) *SyncFromCRSResult {
		t.Helper()
		accountPayload := map[string]any{
			"kind":        "openai",
			"id":          "crs-openai-image-policy",
			"name":        "OpenAI CRS",
			"isActive":    true,
			"schedulable": true,
			"credentials": creds,
		}
		if sourceExtra != nil {
			accountPayload["extra"] = sourceExtra
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/web/auth/login" {
				_, _ = w.Write([]byte(`{"success":true,"token":"admin-token"}`))
				return
			}
			require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data":    map[string]any{collection: []any{accountPayload}},
			}))
		}))
		t.Cleanup(server.Close)

		cfg := &config.Config{}
		cfg.Security.URLAllowlist.AllowInsecureHTTP = true
		svc := NewCRSSyncService(repo, nil, nil, nil, nil, cfg)
		res, err := svc.SyncFromCRS(context.Background(), SyncFromCRSInput{
			BaseURL:  server.URL,
			Username: "admin",
			Password: "password",
		})
		require.NoError(t, err)
		return res
	}

	t.Run("new CRS OpenAI APIKey defaults to strip", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		res := runSync(t, repo, "openaiResponsesAccounts", map[string]any{"api_key": "sk-crs"}, nil)
		require.Equal(t, 1, res.Created)
		created := repo.byCRSID["crs-openai-image-policy"]
		require.NotNil(t, created)
		require.Equal(t, codexImageGenerationExplicitToolPolicyStrip, created.Extra[featureKeyCodexImageGenerationExplicitToolPolicy])
	})

	t.Run("new CRS OpenAI APIKey preserves explicit allow", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		res := runSync(t, repo, "openaiResponsesAccounts", map[string]any{"api_key": "sk-crs"}, map[string]any{
			featureKeyCodexImageGenerationExplicitToolPolicy: codexImageGenerationExplicitToolPolicyAllow,
		})
		require.Equal(t, 1, res.Created)
		created := repo.byCRSID["crs-openai-image-policy"]
		require.NotNil(t, created)
		require.Equal(t, codexImageGenerationExplicitToolPolicyAllow, created.Extra[featureKeyCodexImageGenerationExplicitToolPolicy])
	})

	t.Run("existing CRS OpenAI APIKey update does not inject strip", func(t *testing.T) {
		existing := &Account{
			ID:          77,
			Name:        "existing-openai",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": "sk-old"},
			Extra:       map[string]any{"crs_account_id": "crs-openai-image-policy"},
		}
		repo := newCodexImagePolicyAccountRepoStub(existing)
		res := runSync(t, repo, "openaiResponsesAccounts", map[string]any{"api_key": "sk-new"}, nil)
		require.Equal(t, 1, res.Updated)
		updated := repo.byCRSID["crs-openai-image-policy"]
		require.NotNil(t, updated)
		require.NotContains(t, updated.Extra, featureKeyCodexImageGenerationExplicitToolPolicy)
	})

	t.Run("new CRS OpenAI OAuth does not default to strip", func(t *testing.T) {
		repo := newCodexImagePolicyAccountRepoStub()
		res := runSync(t, repo, "openaiOAuthAccounts", map[string]any{"access_token": "oauth-crs"}, nil)
		require.Equal(t, 1, res.Created)
		created := repo.byCRSID["crs-openai-image-policy"]
		require.NotNil(t, created)
		require.NotContains(t, created.Extra, featureKeyCodexImageGenerationExplicitToolPolicy)
	})
}

func TestOpenAIGatewayServiceForward_NewlyCreatedAPIKeyAccountSkipsBridgeInRedirectGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)

	repo := newCodexImagePolicyAccountRepoStub()
	adminSvc := &adminServiceImpl{accountRepo: repo}
	account, err := adminSvc.CreateAccount(context.Background(), &CreateAccountInput{
		Name:                 "new-relay",
		Platform:             PlatformOpenAI,
		Type:                 AccountTypeAPIKey,
		Credentials:          map[string]any{"api_key": "sk-relay"},
		SkipDefaultGroupBind: true,
	})
	require.NoError(t, err)

	upstream := &httpUpstreamRecorder{
		resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"resp_no_inject","model":"gpt-5.4","usage":{"input_tokens":2,"output_tokens":1}}`)),
		},
	}
	svc := newOpenAIImageGenerationControlTestService(upstream)
	c, _ := newOpenAIImageGenerationControlTestContext(false, "codex_cli_rs/0.98.0")
	redirectGroupID := int64(6)
	apiKey := getAPIKeyFromContext(c)
	apiKey.Group.Platform = PlatformOpenAI
	apiKey.Group.ResponsesImageGenerationRedirectGroupID = &redirectGroupID

	body := []byte(`{"model":"gpt-5.4","input":"hello","stream":false}`)
	result, err := svc.Forward(context.Background(), c, account, body)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, upstream.lastReq)
	require.False(t, gjson.GetBytes(upstream.lastBody, `tools.#(type=="image_generation")`).Exists())
}
