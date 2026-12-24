package repository

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func stickyCutRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return server, client
}

func TestGatewayCacheStickyCutAcrossGroupsAndReplicas(t *testing.T) {
	server, client := stickyCutRedis(t)
	ctx := context.Background()
	cache := NewGatewayCache(client)
	otherClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = otherClient.Close() })
	other := NewGatewayCache(otherClient)
	now := time.UnixMicro(1780000000123456)
	server.SetTime(now)
	const account = int64(9007199254740993)
	const cutKey = "sticky_session_cut:account:9007199254740993"

	cutAt, err := cache.GetAccountStickyCutAt(ctx, account)
	require.NoError(t, err)
	require.Zero(t, cutAt)
	require.NoError(t, server.Set("sticky_session:1:legacy", strconv.FormatInt(account, 10)))
	id, err := cache.GetSessionAccountID(ctx, 1, "legacy")
	require.NoError(t, err)
	require.Equal(t, account, id)
	require.NoError(t, cache.SetSessionAccountID(ctx, 2, "session", account, 1500*time.Millisecond))
	value, err := server.Get("sticky_session:2:session")
	require.NoError(t, err)
	require.Equal(t, "9007199254740993:1780000000123456", value)
	require.Equal(t, 1500*time.Millisecond, server.TTL("sticky_session:2:session"))
	require.NoError(t, cache.SetSessionAccountID(ctx, 3, "session", 42, time.Hour))

	server.SetTime(now.Add(time.Microsecond))
	cutAt, err = other.InvalidateAccountStickySessions(ctx, account)
	require.NoError(t, err)
	require.Equal(t, now.UnixMicro()+1, cutAt)
	require.Equal(t, 24*time.Hour, server.TTL(cutKey))
	stored, err := cache.GetAccountStickyCutAt(ctx, account)
	require.NoError(t, err)
	require.Equal(t, cutAt, stored)
	require.True(t, server.Exists("sticky_session:1:legacy"))
	_, err = cache.GetSessionAccountID(ctx, 1, "legacy")
	require.ErrorIs(t, err, service.ErrStickySessionNotFound)
	require.False(t, server.Exists("sticky_session:1:legacy"))
	_, err = cache.GetSessionAccountID(ctx, 2, "session")
	require.ErrorIs(t, err, service.ErrStickySessionNotFound)
	require.False(t, server.Exists("sticky_session:2:session"))
	id, err = cache.GetSessionAccountID(ctx, 3, "session")
	require.NoError(t, err)
	require.Equal(t, int64(42), id)

	for _, us := range []int64{cutAt, cutAt + 1} {
		server.SetTime(time.UnixMicro(us))
		require.NoError(t, cache.SetSessionAccountID(ctx, 2, "session", account, time.Hour))
		id, err = other.GetSessionAccountID(ctx, 2, "session")
		require.NoError(t, err)
		require.Equal(t, account, id)
	}
}

func TestGatewayCacheCompareAndBindCutSession(t *testing.T) {
	server, client := stickyCutRedis(t)
	ctx := context.Background()
	cache := NewGatewayCache(client)
	cas, ok := cache.(service.GatewayStickySessionCompareCache)
	require.True(t, ok)
	server.SetTime(time.UnixMicro(1780000000000001))
	require.NoError(t, server.Set("sticky_session:1:legacy", "24"))
	require.NoError(t, cache.SetSessionAccountID(ctx, 1, "old", 24, time.Minute))
	require.NoError(t, cache.SetSessionAccountID(ctx, 1, "same", 24, time.Minute))
	server.SetTime(time.UnixMicro(1780000000000002))
	_, err := cache.InvalidateAccountStickySessions(ctx, 24)
	require.NoError(t, err)

	for _, key := range []string{"legacy", "old"} {
		bound, err := cas.CompareAndBindSessionAccountID(ctx, 1, key, 77, nil, time.Minute)
		require.NoError(t, err)
		require.True(t, bound)
		value, err := server.Get(buildSessionKey(1, key))
		require.NoError(t, err)
		require.Equal(t, "77:1780000000000002", value)
	}
	bound, err := cas.CompareAndBindSessionAccountID(ctx, 1, "same", 24, nil, time.Minute)
	require.NoError(t, err)
	require.True(t, bound)
	id, err := cache.GetSessionAccountID(ctx, 1, "same")
	require.NoError(t, err)
	require.Equal(t, int64(24), id)

	server.SetTime(time.UnixMicro(1780000000000003))
	bound, err = cas.CompareAndBindSessionAccountID(ctx, 1, "same", 24, nil, time.Hour)
	require.NoError(t, err)
	require.True(t, bound)
	require.Equal(t, time.Hour, server.TTL("sticky_session:1:same"))
	value, err := server.Get("sticky_session:1:same")
	require.NoError(t, err)
	require.Equal(t, "24:1780000000000002", value)
}

func TestStickyCutPreservesResponseAndVideoOwners(t *testing.T) {
	server, client := stickyCutRedis(t)
	ctx := context.Background()
	cache := NewGatewayCache(client)
	writer := service.NewOpenAIWSStateStore(cache)
	grok := service.NewOpenAIGatewayService(
		nil, nil, nil, nil, nil, nil, nil, cache, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	groupID := int64(7)
	now := time.UnixMicro(1780000000123456)
	server.SetTime(now)
	require.NoError(t, writer.BindResponseAccount(ctx, groupID, "resp_1", 41, time.Hour))
	require.NoError(t, writer.BindHTTPResponseOwner(ctx, groupID, "resp_1", 42, 43, time.Hour))
	require.NoError(t, grok.BindGrokMediaVideoRequestAccount(ctx, &groupID, "video", 42, 43, 41))
	videoKey := "openai:" + service.GrokMediaVideoRequestSessionHash("video", 42, 43)
	require.Equal(t, 24*time.Hour, server.TTL(buildSessionKey(groupID, videoKey)))

	server.SetTime(now.Add(time.Second))
	for _, id := range []int64{41, 42, 43} {
		_, err := cache.InvalidateAccountStickySessions(ctx, id)
		require.NoError(t, err)
	}
	reader := service.NewOpenAIWSStateStore(NewGatewayCache(client))
	accountID, err := reader.GetResponseAccount(ctx, groupID, "resp_1")
	require.NoError(t, err)
	require.Equal(t, int64(41), accountID)
	userID, keyID, found, err := reader.GetHTTPResponseOwner(ctx, groupID, "resp_1")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, int64(42), userID)
	require.Equal(t, int64(43), keyID)
	accountID, err = grok.ResolveGrokMediaVideoRequestAccount(ctx, &groupID, "video", 42, 43)
	require.NoError(t, err)
	require.Equal(t, int64(41), accountID)
	require.NoError(t, reader.DeleteResponseAccount(ctx, groupID, "resp_1"))
	accountID, err = reader.GetResponseAccount(ctx, groupID, "resp_1")
	require.NoError(t, err)
	require.Zero(t, accountID)
}

func TestStickyCutRedisErrorsAreNotMisses(t *testing.T) {
	server, client := stickyCutRedis(t)
	ctx := context.Background()
	cache := NewGatewayCache(client)
	const key = "sticky_session:1:session"
	require.NoError(t, server.Set(key, "27"))
	require.NoError(t, client.SAdd(ctx, "sticky_session_cut:account:27", "bad").Err())
	_, err := cache.GetAccountStickyCutAt(ctx, 27)
	require.ErrorContains(t, err, "WRONGTYPE")
	_, err = cache.GetSessionAccountID(ctx, 1, "session")
	require.ErrorContains(t, err, "WRONGTYPE")
	cas, ok := cache.(service.GatewayStickySessionCompareCache)
	require.True(t, ok)
	bound, err := cas.CompareAndBindSessionAccountID(ctx, 1, "session", 99, nil, time.Minute)
	require.ErrorContains(t, err, "WRONGTYPE")
	require.False(t, bound)
	id, err := cache.GetStickyRawInt64(ctx, 1, "session")
	require.NoError(t, err)
	require.Equal(t, int64(27), id)

	require.NoError(t, server.Set(key, "27:invalid"))
	_, err = cache.GetSessionAccountID(ctx, 1, "session")
	require.Error(t, err)
	require.NotErrorIs(t, err, service.ErrStickySessionNotFound)
	require.NoError(t, cache.DeleteStickyRawKey(ctx, 1, "session"))
	_, err = cache.GetStickyRawInt64(ctx, 1, "session")
	require.ErrorIs(t, err, service.ErrStickySessionNotFound)
	require.NoError(t, client.SAdd(ctx, key, "bad").Err())
	_, err = cache.GetStickyRawInt64(ctx, 1, "session")
	require.ErrorContains(t, err, "WRONGTYPE")
	_, err = cache.GetSessionAccountID(ctx, 1, "session")
	require.ErrorContains(t, err, "WRONGTYPE")

	server.SetError("ERR redis unavailable")
	_, err = cache.InvalidateAccountStickySessions(ctx, 27)
	require.ErrorContains(t, err, "redis unavailable")
	require.ErrorContains(t, cache.SetSessionAccountID(ctx, 1, "other", 27, time.Hour), "redis unavailable")
	store := service.NewOpenAIWSStateStore(cache)
	_, err = store.GetResponseAccount(ctx, 1, "resp_1")
	require.ErrorContains(t, err, "redis unavailable")
	_, _, _, err = store.GetHTTPResponseOwner(ctx, 1, "resp_1")
	require.ErrorContains(t, err, "redis unavailable")
}

func TestClearAccountSessionsRemovesOnlyTargetZSet(t *testing.T) {
	server, client := stickyCutRedis(t)
	ctx := context.Background()
	limits := NewSessionLimitCache(client, 5)
	for _, id := range []int64{11, 12} {
		require.NoError(t, client.ZAdd(ctx, sessionLimitKey(id), redis.Z{Score: 1, Member: "session"}).Err())
	}
	require.NoError(t, limits.ClearAccountSessions(ctx, 11))
	require.NoError(t, limits.ClearAccountSessions(ctx, 11))
	require.False(t, server.Exists("session_limit:account:11"))
	require.True(t, server.Exists("session_limit:account:12"))
}
