package call

import (
	"path"
	"strings"
)

const readRenderingKind = "read"

var readStockIntents = map[string]string{
	".avif": stockIntentReadImage,
	".bmp":  stockIntentReadImage,
	".gif":  stockIntentReadImage,
	".heic": stockIntentReadImage,
	".ico":  stockIntentReadImage,
	".jpeg": stockIntentReadImage,
	".jpg":  stockIntentReadImage,
	".png":  stockIntentReadImage,
	".svg":  stockIntentReadImage,
	".tif":  stockIntentReadImage,
	".tiff": stockIntentReadImage,
	".webp": stockIntentReadImage,

	".avi":  stockIntentReadVideo,
	".m4v":  stockIntentReadVideo,
	".mkv":  stockIntentReadVideo,
	".mov":  stockIntentReadVideo,
	".mp4":  stockIntentReadVideo,
	".mpeg": stockIntentReadVideo,
	".mpg":  stockIntentReadVideo,
	".webm": stockIntentReadVideo,

	".aac":  stockIntentReadAudio,
	".flac": stockIntentReadAudio,
	".m4a":  stockIntentReadAudio,
	".mp3":  stockIntentReadAudio,
	".ogg":  stockIntentReadAudio,
	".opus": stockIntentReadAudio,
	".wav":  stockIntentReadAudio,
}

var stockIntents = map[string]string{
	readRenderingKind: stockIntentRead,
	"skill":           stockIntentSkill,
	"ls":              stockIntentList,
	"find":            stockIntentFind,
	"grep":            stockIntentGrep,
	"write":           stockIntentWrite,
	"edit":            stockIntentEdit,

	"bash":              stockIntentBash,
	"bash_host_network": stockIntentBash,

	"task":         stockIntentTask,
	"task_status":  stockIntentTaskStatus,
	"task_output":  stockIntentTaskOutput,
	"task_stop":    stockIntentTaskStop,
	"task_restart": stockIntentTaskRestart,
	"task_discard": stockIntentTaskDiscard,
	"task_list":    stockIntentTaskList,

	"subagent":        stockIntentSubagent,
	"subagent_start":  stockIntentSubagentStart,
	"subagent_send":   stockIntentSubagentSend,
	"subagent_status": stockIntentSubagentStatus,
	"subagent_output": stockIntentSubagentOutput,
	"subagent_stop":   stockIntentSubagentStop,
	"subagent_list":   stockIntentSubagentList,
	"subagent_models": stockIntentSubagentModels,

	"forward":        stockIntentForward,
	"forward_add":    stockIntentForwardAdd,
	"forward_remove": stockIntentForwardRemove,
	"forward_list":   stockIntentForwardList,

	"lookup":         stockIntentLookup,
	"fetch":          stockIntentFetch,
	"title":          stockIntentTitle,
	"draw":           stockIntentDraw,
	"message_parent": stockIntentMessageParent,
}

func stockIntent(renderingKind string, name string, subject string) string {
	if renderingKind == readRenderingKind {
		if intent, isKnown := readStockIntents[strings.ToLower(path.Ext(subject))]; isKnown {
			return intent
		}
	}
	if intent, isKnown := stockIntents[renderingKind]; isKnown {
		return intent
	}
	if intent, isKnown := stockIntents[name]; isKnown {
		return intent
	}

	return stockIntentOther
}
