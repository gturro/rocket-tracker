CREATE TABLE device_saved_configurations (
    device_id TEXT PRIMARY KEY NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    configuration TEXT NOT NULL CHECK (json_valid(configuration))
);

INSERT INTO device_saved_configurations(device_id, configuration)
SELECT device_id, configuration FROM device_initial_configurations;

INSERT INTO device_saved_configurations(device_id, configuration)
SELECT device_id, json_remove(payload, '$.wifi.password')
FROM pending_device_actions WHERE json_valid(payload)
ON CONFLICT(device_id) DO UPDATE SET
    configuration = json_patch(device_saved_configurations.configuration, excluded.configuration);

CREATE TRIGGER initialize_saved_device_configuration AFTER INSERT ON device_initial_configurations
BEGIN
    INSERT INTO device_saved_configurations(device_id, configuration)
    VALUES (NEW.device_id, NEW.configuration);
END;

CREATE TRIGGER save_queued_device_configuration AFTER INSERT ON pending_device_actions
WHEN json_valid(NEW.payload)
BEGIN
    INSERT INTO device_saved_configurations(device_id, configuration)
    VALUES (NEW.device_id, json_remove(NEW.payload, '$.wifi.password'))
    ON CONFLICT(device_id) DO UPDATE SET
        configuration = json_patch(device_saved_configurations.configuration, excluded.configuration);
END;

CREATE TRIGGER save_updated_device_configuration AFTER UPDATE OF payload ON pending_device_actions
WHEN json_valid(NEW.payload)
BEGIN
    INSERT INTO device_saved_configurations(device_id, configuration)
    VALUES (NEW.device_id, json_remove(NEW.payload, '$.wifi.password'))
    ON CONFLICT(device_id) DO UPDATE SET
        configuration = json_patch(device_saved_configurations.configuration, excluded.configuration);
END;
