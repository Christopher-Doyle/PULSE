-- 0002_metric_definitions: the built-in metric allowlist.
-- Ingest rejects any metric name that is not defined here. Keep in step with
-- internal/metrics/catalog.go (a test enforces this).

INSERT INTO metric_definition (name, unit, type, description, min_value, max_value) VALUES
    ('cpu.utilisation',    'percent', 'gauge', 'System-wide CPU busy time over the sample interval, derived from counter deltas.', 0, 100),
    ('memory.utilisation', 'percent', 'gauge', 'Used physical memory divided by total physical memory.', 0, 100),
    ('memory.used',        'bytes',   'gauge', 'Physical memory in use.', 0, NULL),
    ('memory.total',       'bytes',   'gauge', 'Total physical memory.', 0, NULL),
    ('disk.utilisation',   'percent', 'gauge', 'Used space on the explicitly selected volume divided by its total size.', 0, 100),
    ('disk.used',          'bytes',   'gauge', 'Used space on the selected volume.', 0, NULL),
    ('disk.total',         'bytes',   'gauge', 'Total size of the selected volume.', 0, NULL);
