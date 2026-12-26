package imagehistory_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/gif"
	"testing"

	"crdx.org/oh/internal/util/imageutil"
	"crdx.org/oh/pkg/wire/internal/imagehistory"
)

func TestStoredAnthropicImageIsBounded(t *testing.T) {
	stored := json.RawMessage(`{"source":{"type":"base64","media_type":"image/png","data":"` +
		base64.StdEncoding.EncodeToString(encodePNG(t, image.Rect(0, 0, 1600, 800))) + `"}}`)

	var history imagehistory.Cache[imagehistory.Anthropic]
	bounded := history.Prepare([]json.RawMessage{stored})[0]
	mediaType, data := getImageSource(t, bounded)
	width, height, isMeasured := imageutil.ReadDimensions(data)
	if mediaType != "image/png" || !isMeasured || width != imageutil.MaxEdge || height != imageutil.MaxEdge/2 {
		t.Errorf("got %s at %dx%d (%t), want image/png at %dx%d", mediaType, width, height, isMeasured, imageutil.MaxEdge, imageutil.MaxEdge/2)
	}
}

func TestStoredAnthropicGIFCarriesItsBoundedMediaType(t *testing.T) {
	var encoded bytes.Buffer
	if err := gif.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 1600, 800)), nil); err != nil {
		t.Fatal(err)
	}
	stored := json.RawMessage(`{"source":{"type":"base64","media_type":"image/gif","data":"` +
		base64.StdEncoding.EncodeToString(encoded.Bytes()) + `"}}`)

	var history imagehistory.Cache[imagehistory.Anthropic]
	bounded := history.Prepare([]json.RawMessage{stored})[0]
	mediaType, data := getImageSource(t, bounded)
	width, _, isMeasured := imageutil.ReadDimensions(data)
	if mediaType != "image/png" || !isMeasured || width != imageutil.MaxEdge {
		t.Errorf("got %s at %d pixels (%t), want image/png at %d pixels", mediaType, width, isMeasured, imageutil.MaxEdge)
	}
}

func TestAnthropicHistoryWithoutAnOversizedImageIsLeftExactlyAsStored(t *testing.T) {
	items := []json.RawMessage{
		json.RawMessage(`{"zebra":1,"apple":2}`),
		json.RawMessage(`{"source":{"media_type":"image/png","data":"` +
			base64.StdEncoding.EncodeToString(encodePNG(t, image.Rect(0, 0, 64, 33))) + `"}}`),
		json.RawMessage(`{"arguments":{"media_type":"image/png","data":"` +
			base64.StdEncoding.EncodeToString(encodePNG(t, image.Rect(0, 0, 1600, 800))) + `"}}`),
		json.RawMessage(`not json at all`),
	}

	var history imagehistory.Cache[imagehistory.Anthropic]
	for index, bounded := range history.Prepare(items) {
		if !bytes.Equal(bounded, items[index]) {
			t.Errorf("item %d was rewritten:\n%s\n%s", index, bounded, items[index])
		}
	}
}

func TestAnthropicHistoryReusesPreparedItemsUntilReset(t *testing.T) {
	var history imagehistory.Cache[imagehistory.Anthropic]
	items := []json.RawMessage{json.RawMessage(`{"source":{"type":"base64","media_type":"image/png","data":"` +
		base64.StdEncoding.EncodeToString(encodePNG(t, image.Rect(0, 0, 1600, 800))) + `"}}`)}

	prepared := history.Prepare(items)
	if allocations := testing.AllocsPerRun(100, func() { history.Prepare(items) }); allocations != 0 {
		t.Errorf("unchanged history allocated %.1f times per preparation", allocations)
	}

	firstPrepared := bytes.Clone(prepared[0])
	appended := json.RawMessage(`{"content":"appended"}`)
	items = append(items, appended)
	prepared = history.Prepare(items)
	if len(prepared) != 2 || !bytes.Equal(prepared[0], firstPrepared) || !bytes.Equal(prepared[1], appended) {
		t.Errorf("appending rebuilt prepared history: %s", prepared)
	}

	replacement := []json.RawMessage{json.RawMessage(`{"content":"replacement"}`)}
	history.Reset()
	prepared = history.Prepare(replacement)
	if !bytes.Equal(prepared[0], replacement[0]) {
		t.Errorf("reset history retained the old item: %s", prepared[0])
	}
}

func getImageSource(t *testing.T, payload []byte) (string, []byte) {
	t.Helper()

	var stored struct {
		Source struct {
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		} `json:"source"`
	}
	if err := json.Unmarshal(payload, &stored); err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(stored.Source.Data)
	if err != nil {
		t.Fatal(err)
	}
	return stored.Source.MediaType, data
}
