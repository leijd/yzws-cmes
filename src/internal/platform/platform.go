package platform

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
)

func ID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

/* ShortID 返回 ID 的随机段（UUID v7 去横线后的最后 12 位 hex），用于单号后缀。
 * 不能取 ID 前 12 位：UUID v7 前段是时间戳，同一毫秒生成的多个单号会重复。 */
func ShortID() string {
	id := strings.ReplaceAll(ID(), "-", "")
	if len(id) > 12 {
		return id[len(id)-12:]
	}
	return id
}

func Now() int64 { return time.Now().UnixMicro() }

func Hash(value []byte) string {
	hash := sha256.Sum256(value)
	return hex.EncodeToString(hash[:])
}

func JSONHash(value any) string {
	body, _ := json.Marshal(value)
	return Hash(body)
}

func Token(bytes int) string {
	value := make([]byte, bytes)
	if _, err := rand.Read(value); err != nil {
		panic(err)
	}
	return hex.EncodeToString(value)
}

func Map(value any) map[string]any {
	body, _ := json.Marshal(value)
	var result map[string]any
	_ = json.Unmarshal(body, &result)
	return result
}
