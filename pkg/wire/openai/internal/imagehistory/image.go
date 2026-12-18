package imagehistory

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"crdx.org/oh/internal/util/imageutil"
)

type Cache struct {
	preparedItems []json.RawMessage
}

func (self *Cache) Prepare(items []json.RawMessage) []json.RawMessage {
	if len(items) < len(self.preparedItems) {
		self.Reset()
	}

	for _, item := range items[len(self.preparedItems):] {
		self.preparedItems = append(self.preparedItems, imageutil.BoundJSON(item, boundValueImages))
	}
	return self.preparedItems
}

func (self *Cache) Reset() {
	self.preparedItems = nil
}

func boundValueImages(value any) (any, bool) {
	switch typedValue := value.(type) {
	case map[string]any:
		wasBounded := false
		for key, item := range typedValue {
			var boundedItem any
			var wasItemBounded bool
			if key == "image_url" {
				boundedItem, wasItemBounded = boundImageURL(item)
			} else {
				boundedItem, wasItemBounded = boundValueImages(item)
			}
			typedValue[key] = boundedItem
			wasBounded = wasBounded || wasItemBounded
		}
		return typedValue, wasBounded
	case []any:
		wasBounded := false
		for index, item := range typedValue {
			boundedItem, wasItemBounded := boundValueImages(item)
			typedValue[index] = boundedItem
			wasBounded = wasBounded || wasItemBounded
		}
		return typedValue, wasBounded
	}

	return value, false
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
