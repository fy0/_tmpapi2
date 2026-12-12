package migrations

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestForkV0228OllamaMigrationFollowsHistoricalSequence(t *testing.T) {
	const previous = "265_channel_pricing_ultrafast_multiplier.sql"
	files, err := fs.Glob(FS, "*.sql")
	require.NoError(t, err)
	require.NotContains(t, files, "243_ollama_cloud_channel_monitor_provider.sql")

	previousIndex := slices.Index(files, previous)
	require.Equal(t, 314, previousIndex, "historical migrations must keep their order and identities")
	require.Greater(t, len(files), previousIndex+1)
	require.Equal(t, ollamaCloudMonitorProviderMigrationFile, files[previousIndex+1])

	history := sha256.New()
	for _, name := range files[:previousIndex+1] {
		data, err := FS.ReadFile(name)
		require.NoError(t, err)
		_, _ = history.Write([]byte(name))
		_, _ = history.Write([]byte{0})
		_, _ = history.Write(data)
		_, _ = history.Write([]byte{0})
	}
	require.Equal(t, "665583b043cc09edd47dc654dad59ebde5eee08ea0875e04b2a761109dcfc122",
		fmt.Sprintf("%x", history.Sum(nil)), "historical migration filenames or SQL bytes changed")

	sql, err := FS.ReadFile(ollamaCloudMonitorProviderMigrationFile)
	require.NoError(t, err)
	require.Equal(t, "71bbc7247112b678a35bfd10b21cbbe8f1e28bfd5053ebe9d723f268fc312a9e",
		fmt.Sprintf("%x", sha256.Sum256(sql)), "Ollama Cloud migration differs from the upstream SQL")
}
