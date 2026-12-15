-- 0003_alert_state: keep the whole evaluator state durable.
-- A pending breach needs its start time and worst value to survive a
-- restart, so the duration rule is not reset by restarting the server.

ALTER TABLE alert_rule_state ADD COLUMN started_at INTEGER;
ALTER TABLE alert_rule_state ADD COLUMN peak_value REAL;
ALTER TABLE alert_rule_state ADD COLUMN last_value REAL;
