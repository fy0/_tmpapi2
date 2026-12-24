package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type stickyReadFailure struct {
	stubGatewayCache
	key string
	err error
}

func (c *stickyReadFailure) GetSessionAccountID(ctx context.Context, groupID int64, key string) (int64, error) {
	if key == c.key {
		return 0, c.err
	}
	return c.stubGatewayCache.GetSessionAccountID(ctx, groupID, key)
}

func TestStickyLegacyFallbackPropagatesReadFailures(t *testing.T) {
	ctx := withOpenAILegacySessionHash(context.Background(), "old")
	cache := &stickyReadFailure{err: errors.New("redis unavailable")}
	cache.sessionBindings = map[string]int64{"openai:old": 7}
	svc := &OpenAIGatewayService{cache: cache}
	for _, key := range []string{"openai:new", "openai:old"} {
		cache.key = key
		id, err := svc.getStickySessionAccountID(ctx, nil, "new")
		require.ErrorIs(t, err, cache.err)
		require.Zero(t, id)
	}
}

type stickyCutTestCache struct {
	GatewayCache
	ids   []int64
	cutAt int64
	err   error
}

func (c *stickyCutTestCache) InvalidateAccountStickySessions(_ context.Context, id int64) (int64, error) {
	c.ids = append(c.ids, id)
	return c.cutAt, c.err
}

func (c *stickyCutTestCache) GetAccountStickyCutAt(_ context.Context, id int64) (int64, error) {
	if id != 7 {
		return 0, nil
	}
	return c.cutAt, c.err
}

func TestDigestSessionCutEvictsOnlyStaleMatches(t *testing.T) {
	ctx := context.Background()
	store := NewDigestSessionStore()
	defer store.Close()
	cache := &stickyCutTestCache{}
	gateway := &GatewayService{digestStore: store, cache: cache}
	require.NoError(t, gateway.SaveGeminiSession(ctx, 1, "gemini", "a-b", "old", 7, ""))
	require.NoError(t, gateway.SaveAnthropicSession(ctx, 2, "anthropic", "c", "old", 7, ""))
	store.Save(1, "other", "a", "other", 8, "")

	cache.err = errors.New("redis unavailable")
	_, _, _, found := gateway.FindGeminiSession(ctx, 1, "gemini", "a-b-c")
	require.False(t, found)
	require.Equal(t, 3, store.cache.ItemCount())
	cache.err = nil
	cache.cutAt = time.Now().UnixMicro() + 1
	_, _, _, found = gateway.FindGeminiSession(ctx, 1, "gemini", "a-b-c")
	require.False(t, found)
	_, _, _, found = gateway.FindAnthropicSession(ctx, 2, "anthropic", "c-d")
	require.False(t, found)
	require.Equal(t, 1, store.cache.ItemCount())
	_, _, _, found = gateway.FindGeminiSession(ctx, 1, "other", "a-b")
	require.True(t, found)

	cache.cutAt = 0
	_, _, _, found = gateway.FindGeminiSession(ctx, 1, "gemini", "a-b-c")
	require.False(t, found)
	cache.cutAt = time.Now().UnixMicro()
	require.NoError(t, gateway.SaveGeminiSession(ctx, 1, "gemini", "a-b", "new", 7, ""))
	uuid, id, matched, found := gateway.FindGeminiSession(ctx, 1, "gemini", "a-b-c")
	require.True(t, found)
	require.Equal(t, "new", uuid)
	require.Equal(t, int64(7), id)
	require.Equal(t, "a-b", matched)
}

type stickyCutSessionLimits struct {
	SessionLimitCache
	ids []int64
	err error
}

func (c *stickyCutSessionLimits) ClearAccountSessions(_ context.Context, id int64) error {
	c.ids = append(c.ids, id)
	return c.err
}

type stickyCutAccountRepo struct {
	*upstreamBillingProbeAccountRepo
	getErr error
	err    error
}

func (r *stickyCutAccountRepo) GetByID(ctx context.Context, id int64) (*Account, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	return r.upstreamBillingProbeAccountRepo.GetByID(ctx, id)
}

func (r *stickyCutAccountRepo) Update(ctx context.Context, account *Account) error {
	if r.err != nil {
		return r.err
	}
	return r.upstreamBillingProbeAccountRepo.Update(ctx, account)
}

func TestAdminStickyCutOnlyAfterExplicitSuccessfulUpdate(t *testing.T) {
	ctx := context.Background()
	repo := &stickyCutAccountRepo{upstreamBillingProbeAccountRepo: &upstreamBillingProbeAccountRepo{
		accounts: map[int64]*Account{
			7: {ID: 7, Platform: PlatformAnthropic, Type: AccountTypeOAuth, Schedulable: true},
			8: {ID: 8, Platform: PlatformAnthropic, Type: AccountTypeSetupToken},
		},
	}}
	cache := &stickyCutTestCache{cutAt: 1780000000123456}
	limits := &stickyCutSessionLimits{}
	gateway := &GatewayService{cache: cache, sessionLimitCache: limits}
	admin := &adminServiceImpl{accountRepo: repo, stickySessionInvalidator: gateway}
	priority, loadFactor := 25, 1
	enabled, disabled := true, false
	update := &UpdateAccountInput{Priority: &priority, LoadFactor: &loadFactor}
	bulk := &BulkUpdateAccountsInput{AccountIDs: []int64{7, 8}, Priority: &priority}
	for _, flag := range []*bool{nil, &disabled} {
		update.ClearStickySessions = flag
		bulk.ClearStickySessions = flag
		_, err := admin.UpdateAccount(ctx, 7, update)
		require.NoError(t, err)
		_, err = admin.BulkUpdateAccounts(ctx, bulk)
		require.NoError(t, err)
	}
	require.Empty(t, cache.ids)
	require.Empty(t, limits.ids)

	update.ClearStickySessions = &enabled
	bulk.ClearStickySessions = &enabled
	repo.err = errors.New("db update failed")
	_, err := admin.UpdateAccount(ctx, 7, update)
	require.ErrorIs(t, err, repo.err)
	require.Empty(t, cache.ids)
	repo.err = nil
	account, err := admin.UpdateAccount(ctx, 7, update)
	require.NoError(t, err)
	require.True(t, account.Schedulable)
	require.Equal(t, []int64{7}, cache.ids)
	result, err := admin.BulkUpdateAccounts(ctx, bulk)
	require.NoError(t, err)
	require.Equal(t, []int64{7, 8}, result.SuccessIDs)
	require.Equal(t, []int64{7, 7, 8}, cache.ids)
	require.Equal(t, cache.ids, limits.ids)

	cache.err = errors.New("redis write failed")
	_, err = admin.UpdateAccount(ctx, 7, update)
	require.ErrorIs(t, err, cache.err)
	_, err = admin.BulkUpdateAccounts(ctx, bulk)
	require.ErrorIs(t, err, cache.err)
	require.Len(t, limits.ids, 3)
}

func TestAdminClearAccountStickySessions(t *testing.T) {
	ctx := context.Background()
	repo := &stickyCutAccountRepo{upstreamBillingProbeAccountRepo: &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{7: {ID: 7}}}}
	cache := &stickyCutTestCache{cutAt: 1780000000123456}
	limits := &stickyCutSessionLimits{}
	gateway := &GatewayService{cache: cache, sessionLimitCache: limits}
	admin := &adminServiceImpl{accountRepo: repo, stickySessionInvalidator: gateway}
	_, err := admin.ClearAccountStickySessions(ctx, 8)
	require.ErrorIs(t, err, ErrAccountNotFound)
	repo.getErr = errors.New("db unavailable")
	_, err = admin.ClearAccountStickySessions(ctx, 7)
	require.ErrorIs(t, err, repo.getErr)
	repo.getErr = nil
	require.Empty(t, cache.ids)
	for range 2 {
		cutAt, err := admin.ClearAccountStickySessions(ctx, 7)
		require.NoError(t, err)
		require.Equal(t, cache.cutAt, cutAt)
	}
	require.Equal(t, []int64{7, 7}, limits.ids)
	limits.err = errors.New("unlink failed")
	_, err = admin.ClearAccountStickySessions(ctx, 7)
	require.ErrorIs(t, err, limits.err)
	cache.err = errors.New("redis unavailable")
	_, err = admin.ClearAccountStickySessions(ctx, 7)
	require.ErrorIs(t, err, cache.err)
	require.Len(t, limits.ids, 3)

	admin.stickySessionInvalidator = nil
	_, err = admin.ClearAccountStickySessions(ctx, 7)
	require.Error(t, err)
}

func TestScopedStickyCutRequiresStatusPermission(t *testing.T) {
	fields := map[string]json.RawMessage{"clear_sticky_sessions": json.RawMessage("true")}
	permissions, err := scopedAccountFieldPermissions(fields, false)
	require.NoError(t, err)
	require.Equal(t, []string{"accounts.status"}, permissions)
	_, err = scopedAccountFieldPermissions(fields, true)
	require.Error(t, err)
}
