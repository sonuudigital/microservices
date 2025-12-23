package events

type OutboxEvent struct {
	ID           string `json:"id"`
	AggregateID  string `json:"aggregateId"`
	EventName    string `json:"eventName"`
	Payload      []byte `json:"payload"`
	TraceContext []byte `json:"traceContext"`
	Status       any    `json:"status"`
}
