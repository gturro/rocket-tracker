package mqtt

import (
	"context"
	"fmt"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

type Client struct {
	client       paho.Client
	disconnected chan error
}

type Options struct {
	Broker   string
	ClientID string
	Username string
	Password string
}

func NewClient(opts Options) (*Client, error) {
	return newClient(opts, true, true)
}

// NewPublisherClient leaves reconnect and publish retries to the outbox worker.
func NewPublisherClient(opts Options) (*Client, error) {
	return newClient(opts, false, false)
}

func newClient(opts Options, autoReconnect, connectRetry bool) (*Client, error) {
	disconnected := make(chan error, 1)
	mqttOpts := paho.NewClientOptions()

	mqttOpts.AddBroker(opts.Broker)
	mqttOpts.SetClientID(opts.ClientID)
	mqttOpts.SetUsername(opts.Username)
	mqttOpts.SetPassword(opts.Password)

	mqttOpts.SetAutoReconnect(autoReconnect)
	mqttOpts.SetConnectRetry(connectRetry)
	mqttOpts.SetConnectTimeout(10 * time.Second)
	mqttOpts.SetWriteTimeout(10 * time.Second)
	mqttOpts.SetKeepAlive(30 * time.Second)
	mqttOpts.SetConnectionLostHandler(func(_ paho.Client, err error) {
		select {
		case disconnected <- err:
		default:
		}
	})

	client := paho.NewClient(mqttOpts)

	token := client.Connect()

	if !token.WaitTimeout(15 * time.Second) {
		client.Disconnect(250)
		return nil, fmt.Errorf("MQTT connection timeout")
	}

	if err := token.Error(); err != nil {
		client.Disconnect(250)
		return nil, fmt.Errorf("MQTT connection failed: %w", err)
	}

	return &Client{
		client:       client,
		disconnected: disconnected,
	}, nil
}

// PublishContext waits for broker acknowledgment or cancellation.
func (c *Client) PublishContext(ctx context.Context, topic string, qos byte, retained bool, payload interface{}) error {
	token := c.client.Publish(topic, qos, retained, payload)
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case <-token.Done():
		if err := token.Error(); err != nil {
			return fmt.Errorf("MQTT publish failed: %w", err)
		}
		return nil
	case <-timer.C:
		return fmt.Errorf("MQTT publish timeout: %s", topic)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) Publish(
	topic string,
	qos byte,
	retained bool,
	payload interface{},
) error {
	token := c.client.Publish(topic, qos, retained, payload)

	if !token.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("MQTT publish timeout: %s", topic)
	}

	if err := token.Error(); err != nil {
		return fmt.Errorf("MQTT publish failed: %w", err)
	}

	return nil
}

func (c *Client) Subscribe(
	topic string,
	qos byte,
	callback func(client Client, topic string, payload []byte),
) error {
	token := c.client.Subscribe(topic, qos, func(client paho.Client, message paho.Message) {
		callback(*c, message.Topic(), message.Payload())
	})

	if !token.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("MQTT subscribe timeout: %s", topic)
	}

	if err := token.Error(); err != nil {
		return fmt.Errorf("MQTT subscribe failed: %w", err)
	}

	return nil
}

func (c *Client) Close() {
	if c.client != nil && c.client.IsConnected() {
		c.client.Disconnect(250)
	}
}

func (c *Client) waitForDisconnect(ctx context.Context) error {
	select {
	case err := <-c.disconnected:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
