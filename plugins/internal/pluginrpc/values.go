package pluginrpc

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

func TrimmedText(value any) string {
	text, _ := value.(string)
	return strings.TrimSpace(text)
}

func Int64Value(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case int:
		return int64(typed)
	case int64:
		return typed
	case json.Number:
		if number, err := typed.Int64(); err == nil {
			return number
		}
	case string:
		if number, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64); err == nil {
			return number
		}
	}
	return 0
}

func BoolValue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(typed, "true")
	default:
		return false
	}
}

func FileInput(input map[string]any) (int64, string, error) {
	accountID := Int64Value(input["account_id"])
	if accountID <= 0 {
		return 0, "", errors.New("account_id 必须是正整数")
	}
	fileID, _ := input["file_id"].(string)
	if strings.TrimSpace(fileID) == "" {
		return 0, "", errors.New("缺少 file_id")
	}
	return accountID, fileID, nil
}
