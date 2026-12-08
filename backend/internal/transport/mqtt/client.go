package mqtt

import (
	"fmt"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

type Client struct {
	client paho.Client
}

type Options struct {
	Broker   string
	ClientID string
	Username string
	Password string
}

func NewClient(opts Options) (*Client, error) {
	mqttOpts := paho.NewClientOptions()

	mqttOpts.AddBroker(opts.Broker)
	mqttOpts.SetClientID(opts.ClientID)
	mqttOpts.SetUsername(opts.Username)
	mqttOpts.SetPassword(opts.Password)

	mqttOpts.SetAutoReconnect(true)
	mqttOpts.SetConnectRetry(true)
	mqttOpts.SetConnectTimeout(10 * time.Second)
	mqttOpts.SetKeepAlive(30 * time.Second)

	client := paho.NewClient(mqttOpts)

	token := client.Connect()

	if !token.WaitTimeout(15 * time.Second) {
		return nil, fmt.Errorf("MQTT connection timeout")
	}

	if err := token.Error(); err != nil {
		return nil, fmt.Errorf("MQTT connection failed: %w", err)
	}

	return &Client{
		client: client,
	}, nil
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
