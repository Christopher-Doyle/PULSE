-- A registration token may be bound to one existing device. Only a bound
-- token can rotate that device's agent token (pulse-agent register
-- --replace), and a bound token cannot enrol a new device.
ALTER TABLE registration_token ADD COLUMN for_device_id TEXT REFERENCES device (id) ON DELETE CASCADE;
