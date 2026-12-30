CREATE TABLE device_initial_configurations (
    device_id TEXT PRIMARY KEY NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    configuration TEXT NOT NULL CHECK (json_valid(configuration))
);

CREATE TRIGGER initialize_device_configuration AFTER INSERT ON devices
BEGIN
    INSERT INTO device_initial_configurations(device_id, configuration)
    VALUES (NEW.id, '{"brightness":128,"timezone":{"name":"Europe/Madrid","posixRule":"CET-1CEST,M3.5.0/2,M10.5.0/3"},"timeFormat":"12-hour","dateFormat":"DD/MM","nightBrightness":{"enabled":false,"start":"22:00","end":"07:00","brightness":32}}');
END;
