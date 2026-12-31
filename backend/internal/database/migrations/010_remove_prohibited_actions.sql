DELETE FROM pending_device_actions
WHERE CASE WHEN json_valid(payload) THEN json_type(payload, '$.resetNvs') IS NOT NULL ELSE 0 END;
