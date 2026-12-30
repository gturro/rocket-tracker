package brokerprovisioning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/gturro/rocket-tracker/backend/internal/repository"
)

const (
	deviceRole    = "device-read"
	publisherRole = "publisher-write"
	ingestionRole = "ingestion-read"
	adminRole     = "admin"
)

type DynamicSecurity interface {
	Request(context.Context, string, map[string]any) (json.RawMessage, error)
}

type ServiceCredentials struct {
	PublisherUsername string
	PublisherPassword string
	IngestionUsername string
	IngestionPassword string
}

type Service struct {
	store       *repository.Store
	dynamic     DynamicSecurity
	credentials ServiceCredentials
}

func New(store *repository.Store, dynamic DynamicSecurity, credentials ServiceCredentials) (*Service, error) {
	if store == nil || dynamic == nil {
		return nil, fmt.Errorf("broker provisioning dependencies are required")
	}
	for _, value := range []string{
		credentials.PublisherUsername,
		credentials.PublisherPassword,
		credentials.IngestionUsername,
		credentials.IngestionPassword,
	} {
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("publisher and ingestion MQTT credentials are required")
		}
	}
	if credentials.PublisherUsername == credentials.IngestionUsername {
		return nil, fmt.Errorf("publisher and ingestion MQTT identities must be distinct")
	}
	return &Service{store: store, dynamic: dynamic, credentials: credentials}, nil
}

func (s *Service) Initialize(ctx context.Context) error {
	adminACLs := []any{
		acl("publishClientSend", "$CONTROL/dynamic-security/#", true),
		acl("publishClientReceive", "$CONTROL/dynamic-security/#", true),
		acl("subscribePattern", "$CONTROL/dynamic-security/#", true),
		acl("unsubscribePattern", "$CONTROL/dynamic-security/#", true),
	}
	if _, err := s.dynamic.Request(ctx, "modifyRole", map[string]any{"rolename": adminRole, "acls": adminACLs}); err != nil {
		return fmt.Errorf("restrict dynamic security management role: %w", err)
	}
	defaultACLs := []any{
		map[string]any{"acltype": "publishClientSend", "allow": false},
		map[string]any{"acltype": "publishClientReceive", "allow": false},
		map[string]any{"acltype": "subscribe", "allow": false},
		map[string]any{"acltype": "unsubscribe", "allow": true},
	}
	if _, err := s.dynamic.Request(ctx, "setDefaultACLAccess", map[string]any{"acls": defaultACLs}); err != nil {
		return fmt.Errorf("set dynamic security default ACLs: %w", err)
	}
	for name, acls := range map[string][]any{
		deviceRole: {
			acl("subscribePattern", "launch/status/#", true),
			acl("publishClientReceive", "launch/status/#", true),
		},
		publisherRole: {
			acl("publishClientSend", "launch/status/#", true),
		},
		ingestionRole: {
			acl("subscribePattern", "launch/status/#", true),
			acl("publishClientReceive", "launch/status/#", true),
		},
	} {
		if err := s.ensureRole(ctx, name, acls); err != nil {
			return fmt.Errorf("configure Dynamic Security role %s: %w", name, err)
		}
	}
	if err := s.ensureClient(ctx, s.credentials.PublisherUsername, s.credentials.PublisherPassword, publisherRole, true); err != nil {
		return fmt.Errorf("configure publisher MQTT client: %w", err)
	}
	if err := s.ensureClient(ctx, s.credentials.IngestionUsername, s.credentials.IngestionPassword, ingestionRole, true); err != nil {
		return fmt.Errorf("configure ingestion MQTT client: %w", err)
	}
	return nil
}

func acl(aclType, topic string, allow bool) map[string]any {
	return map[string]any{
		"acltype":  aclType,
		"topic":    topic,
		"priority": 10,
		"allow":    allow,
	}
}

func (s *Service) ensureRole(ctx context.Context, name string, acls []any) error {
	fields := map[string]any{"rolename": name, "acls": acls}
	_, err := s.dynamic.Request(ctx, "modifyRole", fields)
	if err == nil {
		return nil
	}
	if !isNotFound(err) {
		return err
	}
	_, err = s.dynamic.Request(ctx, "createRole", fields)
	if isAlreadyExists(err) {
		_, err = s.dynamic.Request(ctx, "modifyRole", fields)
	}
	return err
}

func (s *Service) ensureClient(ctx context.Context, username, password, role string, enabled bool) error {
	fields := map[string]any{
		"username": username,
		"password": password,
		"roles":    []any{map[string]any{"rolename": role, "priority": 10}},
	}
	_, err := s.dynamic.Request(ctx, "getClient", map[string]any{"username": username})
	if err != nil && !isNotFound(err) {
		return err
	}
	if err == nil {
		_, err = s.dynamic.Request(ctx, "modifyClient", fields)
	} else {
		_, err = s.dynamic.Request(ctx, "createClient", fields)
		if isAlreadyExists(err) {
			_, err = s.dynamic.Request(ctx, "getClient", map[string]any{"username": username})
			if err == nil {
				_, err = s.dynamic.Request(ctx, "modifyClient", fields)
			}
		}
	}
	if err != nil {
		return err
	}
	command := "disableClient"
	if enabled {
		command = "enableClient"
	}
	_, err = s.dynamic.Request(ctx, command, map[string]any{"username": username})
	return err
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "not found") || strings.Contains(message, "does not exist")
}

func isAlreadyExists(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "already exists")
}

func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if _, err := s.store.ExpirePendingEnrollments(ctx); err != nil && ctx.Err() == nil {
			log.Printf("expire pending enrollments: %v", err)
		}
		processed, err := s.processOne(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("broker provisioning retry failed: %v", err)
		}
		if processed {
			continue
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) processOne(ctx context.Context) (bool, error) {
	operation, err := s.store.ClaimBrokerSyncOperation(ctx)
	if err != nil {
		if operation != nil {
			if markErr := s.store.MarkBrokerSyncFailed(ctx, operation.CredentialID, err); markErr != nil {
				return true, fmt.Errorf("record broker synchronization failure: %w", markErr)
			}
			return true, fmt.Errorf("load credentials for broker credential %d", operation.CredentialID)
		}
		return false, err
	}
	if operation == nil {
		return false, nil
	}
	switch operation.DesiredState {
	case "pending":
		err = s.ensureClient(ctx, operation.Username, operation.Password, deviceRole, false)
	case "active":
		_, err = s.dynamic.Request(ctx, "enableClient", map[string]any{"username": operation.Username})
	case "revoked":
		_, err = s.dynamic.Request(ctx, "disableClient", map[string]any{"username": operation.Username})
		if isNotFound(err) {
			err = nil
		}
	default:
		err = fmt.Errorf("unknown broker credential state")
	}
	if err != nil {
		if markErr := s.store.MarkBrokerSyncFailed(ctx, operation.CredentialID, err); markErr != nil {
			return true, fmt.Errorf("record broker synchronization failure: %w", markErr)
		}
		return true, fmt.Errorf("synchronize broker credential %d", operation.CredentialID)
	}
	if err := s.store.MarkBrokerSyncApplied(ctx, operation.CredentialID, operation.Generation); err != nil {
		return true, fmt.Errorf("record broker synchronization completion: %w", err)
	}
	return true, nil
}

func (s *Service) WaitForEnrollment(ctx context.Context, enrollmentID, desiredState string) error {
	return waitUntil(ctx, func() (bool, error) {
		_, state, synced, err := s.store.EnrollmentBrokerSyncStatus(ctx, enrollmentID)
		if err != nil {
			return false, err
		}
		if state != desiredState {
			return false, repository.ErrConflict
		}
		return synced, nil
	})
}

func (s *Service) WaitForDeviceRevocation(ctx context.Context, deviceID string) error {
	return waitUntil(ctx, func() (bool, error) {
		return s.store.DeviceBrokerRevocationsSynced(ctx, deviceID)
	})
}

func (s *Service) WaitForReleaseRevocation(ctx context.Context, releaseID string) error {
	return waitUntil(ctx, func() (bool, error) {
		return s.store.ReleaseBrokerRevocationsSynced(ctx, releaseID)
	})
}

func (s *Service) RevokeDevice(ctx context.Context, deviceID string) error {
	if err := s.store.RevokeBrokerCredentialsForDevice(ctx, deviceID); err != nil {
		return err
	}
	return s.WaitForDeviceRevocation(ctx, deviceID)
}

func waitUntil(ctx context.Context, check func() (bool, error)) error {
	timeout := time.NewTimer(8 * time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		done, err := check()
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		select {
		case <-ticker.C:
		case <-timeout.C:
			return errors.New("broker synchronization is pending")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
