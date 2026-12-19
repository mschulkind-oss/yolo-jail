package awsebs

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// SignRequest signs an EBS Direct API request, including every X-Amz-* header.
// payload must be the exact bytes sent in the request body.
func SignRequest(req *http.Request, payload []byte, region string, creds Credentials, now time.Time) error {
	if region == "" || creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
		return fmt.Errorf("EBS signing requires a region and credentials; resolve the AWS fence credentials first")
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	now = now.UTC()
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	digest := sha256.Sum256(payload)
	payloadHash := hex.EncodeToString(digest[:])
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if creds.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", creds.SessionToken)
	} else {
		req.Header.Del("X-Amz-Security-Token")
	}
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headers := map[string][]string{"host": {host}}
	for key, values := range req.Header {
		key = strings.ToLower(key)
		if strings.HasPrefix(key, "x-amz-") {
			headers[key] = append(headers[key], values...)
		}
	}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var canonicalHeaders strings.Builder
	for _, key := range keys {
		values := make([]string, len(headers[key]))
		for i, value := range headers[key] {
			values[i] = strings.Join(strings.Fields(value), " ")
		}
		fmt.Fprintf(&canonicalHeaders, "%s:%s\n", key, strings.Join(values, ","))
	}
	signedHeaders := strings.Join(keys, ";")
	// Non-S3 SigV4 escapes the already escaped path once more. Preserve slash
	// separators, including those distinguishing a literal escaped slash.
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	segments := strings.Split(path, "/")
	for i := range segments {
		segments[i] = awsEscape(segments[i])
	}
	query, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return fmt.Errorf("invalid EBS query: %w; provide valid URL query parameters", err)
	}
	encodedQuery := make(map[string][]string, len(query))
	queryKeys := make([]string, 0, len(query))
	for key, values := range query {
		encodedKey := awsEscape(key)
		queryKeys = append(queryKeys, encodedKey)
		for _, value := range values {
			encodedQuery[encodedKey] = append(encodedQuery[encodedKey], awsEscape(value))
		}
	}
	sort.Strings(queryKeys)
	var pairs []string
	for _, key := range queryKeys {
		values := encodedQuery[key]
		sort.Strings(values)
		for _, value := range values {
			pairs = append(pairs, key+"="+value)
		}
	}
	canonical := strings.Join([]string{req.Method, strings.Join(segments, "/"), strings.Join(pairs, "&"), canonicalHeaders.String(), signedHeaders, payloadHash}, "\n")
	canonicalHash := sha256.Sum256([]byte(canonical))
	scope := day + "/" + region + "/ebs/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(canonicalHash[:])
	key := hmacSHA256([]byte("AWS4"+creds.SecretAccessKey), day)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, "ebs")
	key = hmacSHA256(key, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+creds.AccessKeyID+"/"+scope+", SignedHeaders="+signedHeaders+", Signature="+signature)
	return nil
}

func awsEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func hmacSHA256(key []byte, value string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(value))
	return h.Sum(nil)
}
