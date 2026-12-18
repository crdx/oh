package messages

import (
	"encoding/base64"
	"encoding/json"

	"crdx.org/oh/internal/util/imageutil"
)

type imageHistory struct {
	preparedItems []json.RawMessage
}

func (self *imageHistory) prepare(items []json.RawMessage) []json.RawMessage {
	if len(items) < len(self.preparedItems) {
		self.reset()
	}

	for _, item := range items[len(self.preparedItems):] {
		self.preparedItems = append(self.preparedItems, imageutil.BoundJSON(item, boundValueImages))
	}
	return self.preparedItems
}

func (self *imageHistory) reset() {
	self.preparedItems = nil
}

func boundValueImages(value any) (any, bool) {
	switch typedValue := value.(type) {
	case map[string]any:
		wasBounded := false
		for key, item := range typedValue {
			if key == "source" {
				if source, isSource := item.(map[string]any); isSource && boundImageSource(source) {
					wasBounded = true
					continue
				}
			}
			boundedItem, wasItemBounded := boundValueImages(item)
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
