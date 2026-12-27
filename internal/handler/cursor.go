package handler

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"example.com/order-service/internal/order"
)

type pageToken struct {
	Cursor order.ListOrdersCursor
	Filter order.Filter
}

func parseCursor(query url.Values, filter order.Filter) (*order.ListOrdersCursor, error) {
	if !query.Has("cursor") {
		return nil, nil
	}

	rawCursor := ""
	if values, ok := query["cursor"]; ok {
		if len(values) > 1 {
			return nil, errors.New("cursor must be specified once")
		}
		rawCursor = values[0]
	}

	if rawCursor == "" {
		return nil, errors.New("empty cursor")
	}

	token, err := decodePageToken(rawCursor)
	if err != nil {
		return nil, fmt.Errorf("parse cursor: %w", err)
	}

	if token.Cursor.LastCreatedAt.IsZero() || token.Cursor.LastID <= 0 {
		return nil, errors.New("invalid cursor")
	}

	if !token.Filter.Equal(filter) {
		return nil, errors.New("mismatched filter")
	}

	return &token.Cursor, nil
}

func encodePageToken(token pageToken) (string, error) {
	raw, err := json.Marshal(token)
	if err != nil {
		return "", fmt.Errorf("marshal json: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodePageToken(encoded string) (pageToken, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return pageToken{}, fmt.Errorf("decode base64: %w", err)
	}

	var token pageToken
	if err := json.Unmarshal(raw, &token); err != nil {
		return pageToken{}, fmt.Errorf("unmarshal json: %w", err)
	}

	return token, nil
}
