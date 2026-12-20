package imagehistory

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"crdx.org/oh/internal/util/imageutil"
)

type Format interface {
	boundField(key string, value any) (any, bool, bool)
}

type Anthropic struct{}

type OpenAI struct{}

type Cache[F Format] struct {
	preparedItems []json.RawMessage
}

func (self *Cache[F]) Prepare(items []json.RawMessage) []json.RawMessage {
	if len(items) < len(self.preparedItems) {
		self.Reset()
	}

	for _, item := range items[len(self.preparedItems):] {
		self.preparedItems = append(self.preparedItems, imageutil.BoundJSON(item, boundValueImages[F]))
	}
	return self.preparedItems
}

func (self *Cache[F]) Reset() {
	self.preparedItems = nil
}

func boundValueImages[F Format](value any) (any, bool) {
	switch typedValue := value.(type) {
	case map[string]any:
		var format F
		wasBounded := false
		for key, item := range typedValue {
			boundedItem, wasItemBounded, isImage := format.boundField(key, item)
			if !isImage {
				boundedItem, wasItemBounded = boundValueImages[F](item)
			}
			typedValue[key] = boundedItem
			wasBounded = wasBounded || wasItemBounded
		}
		return typedValue, wasBounded
	case []any:
		wasBounded := false
		for index, item := range typedValue {
			boundedItem, wasItemBounded := boundValueImages[F](item)
			typedValue[index] = boundedItem
			wasBounded = wasBounded || wasItemBounded
		}
		return typedValue, wasBounded
	}

	return value, false
}

func (Anthropic) boundField(key string, value any) (any, bool, bool) {
	if key != "source" {
		return value, false, false
	}
	source, isSource := value.(map[string]any)
	if !isSource || !boundImageSource(source) {
		return value, false, false
	}
	return source, true, true
}

func (OpenAI) boundField(key string, value any) (any, bool, bool) {
	if key != "image_url" {
		return value, false, false
	}
	boundedURL, wasBounded := boundImageURL(value)
	return boundedURL, wasBounded, true
}

func boundImageSource(source map[string]any) bool {
	mediaType, hasMediaType := source["media_type"].(string)
	encodedData, hasData := source["data"].(string)
	if !hasMediaType || !hasData || !imageutil.IsSupported(mediaType) {
		return false
	}

	boundedImage, wasBounded := imageutil.BoundEncoded(mediaType, encodedData)
	if !wasBounded {
		return false
	}

	source["media_type"] = boundedImage.MediaType
	source["data"] = base64.StdEncoding.EncodeToString(boundedImage.Data)

	return true
}

func boundImageURL(value any) (any, bool) {
	switch typedValue := value.(type) {
	case string:
		boundedURL, wasBounded := boundDataURL(typedValue)
		if wasBounded {
			return boundedURL, true
		}
	case map[string]any:
		dataURL, hasURL := typedValue["url"].(string)
		if !hasURL {
			return value, false
		}
		boundedURL, wasBounded := boundDataURL(dataURL)
		if wasBounded {
			typedValue["url"] = boundedURL
			return typedValue, true
		}
	}
	return value, false
}

func boundDataURL(dataURL string) (string, bool) {
	mediaType, encodedData, isDataURL := strings.Cut(dataURL, dataURLSeparator)
	if !isDataURL {
		return "", false
	}

	mediaType = strings.TrimPrefix(mediaType, dataURLPrefix)
	if !imageutil.IsSupported(mediaType) {
		return "", false
	}

	boundedImage, wasBounded := imageutil.BoundEncoded(mediaType, encodedData)
	if !wasBounded {
		return "", false
	}

	return dataURLPrefix + boundedImage.MediaType + dataURLSeparator +
		base64.StdEncoding.EncodeToString(boundedImage.Data), true
}

const (
	dataURLPrefix    = "data:"
	dataURLSeparator = ";base64,"
)
