package uploadutil

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"net/http"
	"sort"
	"strings"

	"litepan/internal/domain"
)

// OSSAuthorization 计算阿里云 OSS 的 Authorization 头，供 115 和广雅上传签名共用。
func OSSAuthorization(method, bucket, objectName, accessKeyID, accessKeySecret string, headers http.Header, sub map[string]string) (string, error) {
	canonicalHeaders := CanonicalOSSHeaders(headers)
	canonicalResource := CanonicalOSSResource(bucket, objectName, sub)
	stringToSign := strings.Join([]string{
		strings.ToUpper(method),
		headers.Get("Content-MD5"),
		headers.Get("Content-Type"),
		headers.Get("Date"),
		canonicalHeaders + canonicalResource,
	}, "\n")
	mac := hmac.New(sha1.New, []byte(accessKeySecret))
	if _, err := mac.Write([]byte(stringToSign)); err != nil {
		return "", domain.Wrap(domain.CodeInternal, err)
	}
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return "OSS " + accessKeyID + ":" + sig, nil
}

// CanonicalOSSHeaders 生成 OSS 规范头：只保留 x-oss-*，按小写名称排序并压平空白。
func CanonicalOSSHeaders(headers http.Header) string {
	type pair struct{ k, v string }
	var ossHeaders []pair
	for k, vs := range headers {
		lower := strings.ToLower(strings.TrimSpace(k))
		if !strings.HasPrefix(lower, "x-oss-") || len(vs) == 0 {
			continue
		}
		normalized := strings.Join(strings.Fields(strings.TrimSpace(vs[0])), " ")
		ossHeaders = append(ossHeaders, pair{lower, normalized})
	}
	sort.Slice(ossHeaders, func(i, j int) bool { return ossHeaders[i].k < ossHeaders[j].k })
	var b strings.Builder
	for _, p := range ossHeaders {
		b.WriteString(p.k)
		b.WriteByte(':')
		b.WriteString(p.v)
		b.WriteByte('\n')
	}
	return b.String()
}

// CanonicalOSSResource 生成 OSS 规范资源，只保留允许的查询子资源并按名称排序。
func CanonicalOSSResource(bucket, objectName string, sub map[string]string) string {
	objectKey := strings.TrimLeft(objectName, "/")
	resource := "/" + bucket + "/" + objectKey
	if len(sub) == 0 {
		return resource
	}
	allowed := map[string]struct{}{
		"uploads": {}, "uploadId": {}, "partNumber": {}, "sequential": {},
	}
	var keys []string
	for k := range sub {
		if _, ok := allowed[k]; ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return resource
	}
	var items []string
	for _, k := range keys {
		v := sub[k]
		if v == "" {
			items = append(items, k)
		} else {
			items = append(items, k+"="+v)
		}
	}
	return resource + "?" + strings.Join(items, "&")
}
