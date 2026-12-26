DROP INDEX IF EXISTS idx_strm_branches_task;
DROP INDEX IF EXISTS idx_cache_retention_account;
DROP INDEX IF EXISTS idx_strm_remote_dir_cache_account;

WITH legacy_ai AS (
    SELECT
        trim(COALESCE((SELECT value FROM configs WHERE key = 'ai_organize_base_url'), ''), char(9,10,11,12,13,32)) AS base_url,
        trim(COALESCE((SELECT value FROM configs WHERE key = 'ai_organize_api_key'), ''), char(9,10,11,12,13,32)) AS api_key,
        trim(COALESCE((SELECT value FROM configs WHERE key = 'ai_organize_model'), ''), char(9,10,11,12,13,32)) AS model,
        trim(COALESCE((SELECT value FROM configs WHERE key = 'ai_organize_instances'), ''), char(9,10,11,12,13,32)) AS instances
)
INSERT INTO configs(key, value)
SELECT
    'ai_organize_instances',
    json_array(json_object(
        'id', lower(hex(randomblob(16))),
        'name', '默认',
        'base_url', CASE WHEN base_url = '' THEN 'https://api.deepseek.com' ELSE base_url END,
        'api_key', api_key,
        'model', CASE WHEN model = '' THEN 'deepseek-chat' ELSE model END,
        'default', json('true')
    ))
FROM legacy_ai
WHERE api_key <> ''
  AND CASE
      WHEN instances = '' OR instances = '[]' THEN 1
      WHEN json_valid(instances) = 0 THEN 1
      WHEN json_type(instances) <> 'array' THEN 1
      WHEN json_array_length(instances) = 0 THEN 1
      ELSE 0
  END = 1
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP;

DELETE FROM configs WHERE key IN ('ai_organize_base_url', 'ai_organize_api_key', 'ai_organize_model');
