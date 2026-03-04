package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/pebbe/zmq4"
)

type ZMQPublisher struct {
	socket *zmq4.Socket
}

func NewZMQPublisher(ip string, port int) (*ZMQPublisher, error) {
	socket, err := zmq4.NewSocket(zmq4.PUB)
	if err != nil {
		return nil, err
	}

	err = socket.Bind(fmt.Sprintf("tcp://%s:%d", ip, port))
	if err != nil {
		return nil, err
	}

	return &ZMQPublisher{
		socket: socket,
	}, nil
}

func (p *ZMQPublisher) Start(
	ctx context.Context,
	heartbeatInterval time.Duration,
	nodeID int,
) chan<- *Event {
	outgoing := make(chan *Event)
	heartbeatTicker := time.NewTicker(heartbeatInterval)

	go func() {
		for {
			select {
			case <-ctx.Done():
				_ = p.socket.Close()
				return
			case event := <-outgoing:
				p.sendEvent(event)
			case <-heartbeatTicker.C:
				p.sendHeartbeat(nodeID)
			}
		}
	}()
	return outgoing
}

func (p *ZMQPublisher) sendEvent(event *Event) {
	// Serialize the event to JSON
	eventData, _ := json.Marshal(event)
	// Publish the event
	_, err := p.socket.Send(string(eventData), 0)
	if err != nil {
		slog.Error("Failed to publish event", "error", err)
	}
}

func (p *ZMQPublisher) sendHeartbeat(nodeID int) {
	heartbeatEvent := Event{
		Type: Heartbeat,
		Data: map[string]any{
			"id":        nodeID,
			"timestamp": time.Now().Unix(),
		},
	}
	eventData, _ := json.Marshal(heartbeatEvent)
	_, err := p.socket.Send(string(eventData), 0)
	if err != nil {
		slog.Error("Failed to publish heartbeat", "error", err)
	}
}
