//go:build unit

package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
)

func TestGPT63ConfiguredRelayCatalog(t *testing.T) {
	t.Parallel()

	const model = "gpt-6.3-astra"
	group := &Group{ID: 63, Platform: PlatformOpenAI}
	relay := Account{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{
			"base_url":      "https://relay.example/v1",
			"model_mapping": map[string]any{model: model},
		},
	}
	svc := &OpenAIGatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{group.ID: {relay}},
	}}
	manifest, configured, err := svc.BuildGroupConfiguredCodexModelsManifest(context.Background(), group, "")
	require.NoError(t, err)
	require.True(t, configured)
	models := decodeCodexManifestModels(t, manifest.Body)
	require.Len(t, models, 1)
	entry := models[0]
	require.Equal(t, model, entry["slug"])
	require.Equal(t, []any{"text", "image"}, entry["input_modalities"])
	require.Equal(t, true, entry["supports_image_detail_original"])
	require.EqualValues(t, 272000, entry["context_window"])
	require.EqualValues(t, 872000, entry["max_context_window"])
	require.Equal(t, false, entry["use_responses_lite"])
	require.Equal(t, CodexModelsManifestETag(manifest.Body), manifest.ETag)
	requireGPT63Instructions(t, entry)
}

func TestGPT63RelayManifestTemplate(t *testing.T) {
	const model = "gpt-6.3-astra"
	legacy := openai.CodexBaseInstructionsForModel("gpt-5.5")
	official := openai.CodexManifestInstructionsForModel(model)
	for _, tc := range []struct{ name, slug, target, input, want string }{
		{"旧模板", model, model, legacy, official},
		{"公开别名", "public", model, legacy, official},
		{"别名缺少模板", "public", model, "", official},
		{"保留自定义模板", model, model, legacy + " 自定义", legacy + " 自定义"},
		{"其他型号", "gpt-5.5", "gpt-5.5", legacy, legacy},
		{"映射到旧型号", model, "gpt-5.5", legacy, legacy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := rawGPT56ResponsesAPIKeyAccount(tc.slug, tc.target)
			messages := map[string]any{"custom": true}
			if tc.input != "" {
				messages["instructions_template"] = tc.input
			}
			body, err := json.Marshal(map[string]any{"models": []any{map[string]any{"slug": tc.slug, "model_messages": messages}}})
			require.NoError(t, err)
			response := &OpenAIModelsResponse{Body: body}
			require.NoError(t, (&OpenAIGatewayService{}).CompleteAPIKeyCodexModelsManifestForClient(response, account))
			entry := decodeCodexManifestModels(t, response.Body)[0]
			require.Equal(t, tc.slug, entry["slug"])
			got := entry["model_messages"].(map[string]any)
			require.Equal(t, true, got["custom"])
			require.True(t, tc.want == got["instructions_template"], "清单模板不符")
			require.Equal(t, CodexModelsManifestETag(response.Body), response.ETag)
		})
	}
}

func requireGPT63Instructions(t *testing.T, entry map[string]any) {
	t.Helper()
	messages, ok := entry["model_messages"].(map[string]any)
	require.True(t, ok)
	template, ok := messages["instructions_template"].(string)
	require.True(t, ok)
	require.True(t, strings.HasPrefix(template, "You are Codex, an agent based on GPT-6."), "模型 %v 返回了错误的提示词", entry["slug"])
	require.Equal(t, openai.CodexManifestInstructionsForModel("gpt-6.3-astra"), template)
}

func TestGPT63CodexCatalogPriorityAudioAndCapabilities(t *testing.T) {
	const model = "gpt-6.3-astra"
	descriptor := newConfiguredCodexModelDescriptor(model)
	require.Equal(t, model, descriptor.Slug)
	require.Equal(t, 1, descriptor.Priority)
	require.Equal(t, int64(272000), descriptor.ContextWindow)
	require.Equal(t, int64(872000), descriptor.MaxContextWindow)
	require.NotNil(t, descriptor.DefaultReasoningLevel)
	require.Equal(t, "low", *descriptor.DefaultReasoningLevel)
	require.NotEmpty(t, descriptor.officialMetadata)

	// Offline catalog priority slots align with openai/codex rust-v0.177.3 both on
	// the struct and after MarshalJSON (which merges officialMetadata).
	for _, tc := range []struct {
		slug     string
		priority int
	}{
		{"gpt-6.3-astra", 1},
		{"gpt-6.2-sol", 2},
		{"gpt-6.2-astra", 3},
		{"gpt-6.1-terra", 4},
		{"gpt-6.1-sol", 5},
	} {
		d := newConfiguredCodexModelDescriptor(tc.slug)
		require.Equal(t, tc.priority, d.Priority, tc.slug)
		encoded, err := json.Marshal(d)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		require.EqualValues(t, tc.priority, decoded["priority"], tc.slug)
	}

	// Synced upstream Codex catalog preserves "persistent" level and its description.
	syncedManifest, err := json.Marshal(map[string][]json.RawMessage{"models": {openai.CodexGPT63AstraMetadata}})
	require.NoError(t, err)
	_, syncedMeta, err := extractUpstreamModelCatalog(syncedManifest, false)
	require.NoError(t, err)
	require.Equal(t, []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, syncedMeta[model].SupportedReasoningLevels)
	require.Equal(t, []string{"text", "image", "audio"}, syncedMeta[model].InputModalities)
	syncedOAuth := Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	syncedOAuth.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Models: syncedMeta})
	syncedBody, err := (&GatewayService{accountRepo: codexModelsVisibilityAccountRepo{byGroup: map[int64][]Account{1: {syncedOAuth}}}}).
		BuildCodexModelsManifestForGroup(context.Background(), &Group{ID: 1, Platform: PlatformOpenAI}, "", []string{model})
	require.NoError(t, err)
	syncedModel := decodeCodexManifestModels(t, syncedBody)[0]
	requireGPT63Instructions(t, syncedModel)
	require.Equal(t, []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, effortsFromManifestModel(t, syncedModel))
	syncedLevels := syncedModel["supported_reasoning_levels"].([]any)
	lastLevel := syncedLevels[len(syncedLevels)-1].(map[string]any)
	require.Equal(t, "persistent", lastLevel["effort"])
	require.Equal(t, "Keep working on long-running tasks", lastLevel["description"])
	require.Equal(t, []any{"text", "image", "audio"}, syncedModel["input_modalities"])

	var raw map[string]any
	require.NoError(t, json.Unmarshal(descriptor.officialMetadata, &raw))
	require.Equal(t, model, raw["slug"])
	require.Equal(t, []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, effortsFromManifestModel(t, raw))
	require.Equal(t, "xhigh", raw["multi_agent_reasoning_effort"])
	require.Equal(t, "v2", raw["multi_agent_version"])
	require.Equal(t, true, raw["use_responses_lite"])
	require.Equal(t, "code_mode_only", raw["tool_mode"])

	// Neither OAuth nor official API key should synthesize an Ultrafast tier.
	for _, kind := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		account := &Account{Platform: PlatformOpenAI, Type: kind}
		caps := accountCodexToolCapabilities(account, model)
		require.NotContains(t, string(caps["service_tiers"]), "ultrafast")
		if kind == AccountTypeAPIKey {
			require.Equal(t, "false", string(caps["use_responses_lite"]))
		} else {
			require.Equal(t, "true", string(caps["use_responses_lite"]))
		}
	}

	// Audio input modality preservation across group manifest and API-key manifest completion.
	oauthAcct := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	officialAPIKey := Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.openai.com/v1"}}
	officialChatBridge := Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.openai.com/v1"}, Extra: map[string]any{"openai_responses_mode": "force_chat_completions"}}
	officialProbedFallback := Account{ID: 6, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.openai.com/v1"}, Extra: map[string]any{"openai_responses_supported": false}}
	relayNoAudio := Account{ID: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example/v1"}}
	relayWithAudio := Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example/v1"}}
	relayWithAudio.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Models: map[string]UpstreamModelMetadata{
			model: {ID: model, InputModalities: []string{"text", "image", "audio"}},
		},
	})

	for _, tc := range []struct {
		name      string
		accounts  []Account
		wantAudio bool
		wantLite  bool
	}{
		{"OAuth subscription preserves bundled audio", []Account{oauthAcct}, true, true},
		{"official OpenAI API key preserves audio on Responses", []Account{officialAPIKey}, true, false},
		{"official OpenAI API key strips audio on Chat bridge", []Account{officialChatBridge}, false, false},
		{"official OpenAI API key strips audio on probed Chat fallback", []Account{officialProbedFallback}, false, false},
		{"third-party relay without audio metadata excludes audio and Responses Lite", []Account{relayNoAudio}, false, false},
		{"third-party relay declaring audio preserves audio without Responses Lite", []Account{relayWithAudio}, true, false},
		{"mixed official and chat-bridged accounts exclude audio", []Account{officialAPIKey, officialChatBridge}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{byGroup: map[int64][]Account{1: tc.accounts}}}
			body, err := svc.BuildCodexModelsManifestForGroup(context.Background(), &Group{ID: 1, Platform: PlatformOpenAI}, "", []string{model})
			require.NoError(t, err)
			models := decodeCodexManifestModels(t, body)
			require.Len(t, models, 1)
			want := []any{"text", "image"}
			if tc.wantAudio {
				want = []any{"text", "image", "audio"}
			}
			require.Equal(t, want, models[0]["input_modalities"])
			requireGPT63Instructions(t, models[0])
			require.Equal(t, tc.wantLite, models[0]["use_responses_lite"])
			tiers, ok := models[0]["service_tiers"].([]any)
			require.True(t, ok)
			require.Len(t, tiers, 1)
			require.Equal(t, "priority", tiers[0].(map[string]any)["id"])
		})
	}

	// Mapped public alias follows target account's audio & Responses Lite capabilities.
	aliasedOfficial := Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.openai.com/v1", "model_mapping": map[string]any{"public": model}}}
	aliasedRelay := Account{ID: 8, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example/v1", "model_mapping": map[string]any{"public": model}}}
	for _, tc := range []struct {
		name    string
		account Account
		want    []any
	}{
		{"official alias keeps audio", aliasedOfficial, []any{"text", "image", "audio"}},
		{"relay alias excludes audio", aliasedRelay, []any{"text", "image"}},
	} {
		t.Run("alias/"+tc.name, func(t *testing.T) {
			svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{byGroup: map[int64][]Account{1: {tc.account}}}}
			body, err := svc.BuildCodexModelsManifestForGroup(context.Background(), &Group{ID: 1, Platform: PlatformOpenAI}, "", []string{"public"})
			require.NoError(t, err)
			models := decodeCodexManifestModels(t, body)
			require.Len(t, models, 1)
			require.Equal(t, tc.want, models[0]["input_modalities"])
			requireGPT63Instructions(t, models[0])
			require.Equal(t, false, models[0]["use_responses_lite"])
		})
	}

	// CompleteAPIKeyCodexModelsManifestForClient stays consistent for official API keys,
	// including dated snapshots and explicit upstream input_modalities overrides.
	for _, tc := range []struct {
		name      string
		source    string
		converted bool
		account   *Account
		want      []any
	}{
		{"official Responses keeps audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &officialAPIKey, []any{"text", "image", "audio"}},
		{"official dated snapshot keeps audio without Responses Lite", `{"data":[{"id":"gpt-6.3-astra-2026-12-11"}]}`, true, &officialAPIKey, []any{"text", "image", "audio"}},
		{"official explicit non-audio list is respected", `{"data":[{"id":"gpt-6.3-astra","input_modalities":["text","image"]}]}`, true, &officialAPIKey, []any{"text", "image"}},
		{"official explicit non-audio manifest is respected", `{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image"]}]}`, false, &officialAPIKey, []any{"text", "image"}},
		{"official Chat bridge strips audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &officialChatBridge, []any{"text", "image"}},
		{"official probed Chat fallback strips audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &officialProbedFallback, []any{"text", "image"}},
		{"relay without audio strips audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &relayNoAudio, []any{"text", "image"}},
		{"relay with audio keeps audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &relayWithAudio, []any{"text", "image", "audio"}},
	} {
		t.Run("api_key_manifest/"+tc.name, func(t *testing.T) {
			source := []byte(tc.source)
			body := source
			if tc.converted {
				body = convertOpenAIModelListToCodexManifestForAccount(source, tc.account)
			}
			response := &OpenAIModelsResponse{
				Body:                         body,
				upstreamSourceBody:           source,
				convertedFromOpenAIModelList: tc.converted,
			}
			require.NoError(t, (&OpenAIGatewayService{}).CompleteAPIKeyCodexModelsManifestForClient(response, tc.account))
			models := decodeCodexManifestModels(t, response.Body)
			require.Len(t, models, 1)
			requireGPT63Instructions(t, models[0])
			require.Equal(t, tc.want, models[0]["input_modalities"])
			require.Equal(t, false, models[0]["use_responses_lite"])
		})
	}
}
