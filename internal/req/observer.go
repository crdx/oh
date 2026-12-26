package req

import (
	"net/http"
	"time"
)

type Request struct {
	StartedAt time.Time
	Method    string
	URL       string
	Protocol  string
	Header    http.Header
	Body      []byte
}

type Response struct {
	ReceivedAt   time.Time
	Protocol     string
	Status       string
	Code         int
	Header       http.Header
	IsCompressed bool
}

type Observer interface {
	OnRequest(request Request) ExchangeObserver
}

type CompressionObserver interface {
	OnCompressionRejection()
}

type ExchangeObserver interface {
	OnResponse(response Response)
	OnBody(readAt time.Time, body []byte)
	OnFinish(finishedAt time.Time, err error, isIncomplete bool)
}
