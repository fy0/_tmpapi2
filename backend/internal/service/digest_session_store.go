package service

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// digestSessionTTL 摘要会话默认 TTL
const digestSessionTTL = 5 * time.Minute

// sessionEntry flat cache 条目
type sessionEntry struct {
	uuid      string
	accountID int64
	savedAt   time.Time
	expiresAt time.Time
}

func (e *sessionEntry) sessionExpiresAt() time.Time { return e.expiresAt }
func (e *sessionEntry) sessionCost() int            { return len(e.uuid) }
func (e *sessionEntry) cloneSessionValue() sessionMemoryValue {
	cloned := *e
	cloned.uuid = strings.Clone(e.uuid)
	return &cloned
}

// DigestSessionStore 内存摘要会话存储（有界 TTL 缓存，增量摘要索引）
// key: "{groupID}:{prefixHash}|{digestChain}" → *sessionEntry
type DigestSessionStore struct {
	cache sessionMemoryCache
	ttl   time.Duration
}

// NewDigestSessionStore 创建内存摘要会话存储
func NewDigestSessionStore() *DigestSessionStore {
	return &DigestSessionStore{
		ttl: digestSessionTTL,
	}
}

func (s *DigestSessionStore) Close() { s.cache.Close() }

// Save 保存摘要会话。oldDigestChain 为 Find 返回的 matchedChain，用于删旧 key。
func (s *DigestSessionStore) Save(groupID int64, prefixHash, digestChain, uuid string, accountID int64, oldDigestChain string) {
	if digestChain == "" {
		return
	}
	ns := buildNS(groupID, prefixHash)
	ttl := s.ttl
	if ttl <= 0 {
		ttl = digestSessionTTL
	}
	now := time.Now()
	s.cache.Store(ns+digestChain, &sessionEntry{uuid: uuid, accountID: accountID, savedAt: now, expiresAt: now.Add(ttl)})
	if oldDigestChain != "" && oldDigestChain != digestChain {
		s.cache.Delete(ns + oldDigestChain)
	}
}

// Find 查找摘要会话，在消息边界上返回最长匹配及对应 matchedChain。
func (s *DigestSessionStore) Find(groupID int64, prefixHash, digestChain string) (uuid string, accountID int64, matchedChain string, found bool) {
	return s.find(context.Background(), nil, groupID, prefixHash, digestChain)
}

func (s *DigestSessionStore) find(ctx context.Context, cache GatewayCache, groupID int64, prefixHash, digestChain string) (string, int64, string, bool) {
	if s == nil || digestChain == "" {
		return "", 0, "", false
	}
	ns := buildNS(groupID, prefixHash)
	val, chain, _ := s.cache.longestDigestPrefix(ns, digestChain)
	entry, ok := val.(*sessionEntry)
	if !ok {
		return "", 0, "", false
	}
	if cache != nil {
		cutAt, err := cache.GetAccountStickyCutAt(ctx, entry.accountID)
		if err != nil {
			// 摘要匹配接口只返回命中状态，校验失败时保留条目并阻止回写。
			slog.WarnContext(ctx, "digest_session_cut_check_failed", "account_id", entry.accountID, "error", err)
			return "", 0, "", false
		}
		if cutAt > 0 && entry.savedAt.UnixMicro() < cutAt {
			s.cache.deleteIfCurrent(ns+chain, entry)
			return "", 0, "", false
		}
	}
	return entry.uuid, entry.accountID, chain, true
}

// buildNS 构建 namespace 前缀
func buildNS(groupID int64, prefixHash string) string {
	return strconv.FormatInt(groupID, 10) + ":" + prefixHash + "|"
}
