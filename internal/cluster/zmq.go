package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/pebbe/zmq4"
)

const ReconnectMAXInterval = time.Second

const externalCommandPortOffset = 1000

func ExternalCommandPort(zmqStartPort, nodeID int) int {
	return zmqStartPort + externalCommandPortOffset + nodeID
}

type ClusterEventsPublisher interface {
	Start(ctx context.Context, heartbeatInterval time.Duration, nodeID int) chan<- *Event
}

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
	outgoing := make(chan *Event, 5)

	go func() {
		for {
			select {
			case <-ctx.Done():
				_ = p.socket.Close()
				return
			case event := <-outgoing:
				slog.Debug("Publishing event", "type", event.Type.String(), "data", event.Data)
				p.sendEvent(event)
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

// func (p *ZMQPublisher) sendHeartbeat(nodeID int) {
// 	heartbeatEvent, err := NewHeartbeatEvent(HeartbeatEventData{
// 		ID:        nodeID,
// 		Timestamp: time.Now().Unix(),
// 	})
// 	if err != nil {
// 		slog.Error("Failed to construct heartbeat event", "error", err)
// 		return
// 	}
// 	eventData, _ := json.Marshal(heartbeatEvent)
// 	_, err = p.socket.Send(string(eventData), 0)
// 	if err != nil {
// 		slog.Error("Failed to publish heartbeat", "error", err)
// 	}
// }
//
type ClusterEventsSubscriber interface {
	subscribe(
		ctx context.Context,
	) <-chan *Event
}

type ZMQSubscriber struct {
	subscriber *zmq4.Socket
}

func NewZMQSubscriber(
	nodes []*Node,
	thisNode int,
	zmqStarPort int,
) (*ZMQSubscriber, error) {
	subscriber, err := zmq4.NewSocket(
		zmq4.SUB)
	if err != nil {
		return nil, fmt.Errorf("failed to create ZMQ SUB socket: %w", err)
	}

	// REQUIRED: ZMQ SUB sockets require a filter. Empty string = subscribe to all.
	if err := subscriber.SetSubscribe(""); err != nil {
		return nil, fmt.Errorf("failed to set subscription filter: %w", err)
	}

	// Configure reconnection backoff (e.g., start at 100ms, max 10s)
	_ = subscriber.SetReconnectIvl(100 * time.Millisecond)
	_ = subscriber.SetReconnectIvlMax(ReconnectMAXInterval)
	_ = subscriber.SetTcpKeepalive(1)
	_ = subscriber.SetTcpKeepaliveIdle(30)

	for idx, node := range nodes {
		if idx == thisNode {
			continue
		}
		slog.Debug("Connecting to node", "node_id", node.ID, "ip", node.IP)

		addr := fmt.Sprintf("tcp://%s:%d", node.IP, zmqStarPort+idx)
		if err := subscriber.Connect(addr); err != nil {
			slog.Error("Failed to connect to node", "node_id", node.ID, "addr", addr, "err", err)
		}
	}

	externalCommandAddr := fmt.Sprintf("tcp://%s:%d", nodes[thisNode].IP, ExternalCommandPort(zmqStarPort, thisNode))
	if err := subscriber.Bind(externalCommandAddr); err != nil {
		return nil, fmt.Errorf("failed to bind external command interface %s: %w", externalCommandAddr, err)
	}
	slog.Info("Bound external command interface", "addr", externalCommandAddr)

	return &ZMQSubscriber{
		subscriber: subscriber,
	}, nil
}

func (z *ZMQSubscriber) subscribe(
	ctx context.Context,
) <-chan *Event {
	incoming := make(chan *Event, 100)
	poller := zmq4.NewPoller()
	poller.Add(z.subscriber, zmq4.POLLIN)

	go func() {
		for {
			select {
			case <-ctx.Done():
				_ = z.subscriber.Close()
				return

			default:
				// Poll with a short timeout to check ctx.Done() frequently
				sockets, err := poller.Poll(100 * time.Millisecond)
				if err != nil {
					slog.Error("ZMQ poll error", "error", err)
					continue
				}

				for _, socket := range sockets {
					if socket.Socket == z.subscriber {
						msg, err := z.subscriber.Recv(0)
						if err != nil {
							slog.Error("ZMQ receive error", "error", err)
							continue
						}

						var event Event
						decoder := json.NewDecoder(bytes.NewReader([]byte(msg)))
						decoder.UseNumber()
						if err := decoder.Decode(&event); err != nil {
							slog.Error("Failed to unmarshal event", "error", err)
							continue
						}

						slog.Debug("Received event", "type", event.Type.String(), "data", event.Data)
						select {
						case incoming <- &event:
						case <-ctx.Done():
							return
						}
					}
				}
			}
		}
	}()
	return incoming
}
