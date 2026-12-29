-- 旧 mo_proxy_* 只服务 TMDB。地址和认证迁移为全局代理配置，
-- 旧启用状态只迁移给 TMDB 开关；直播源、点播源和消息推送不自动启用。
-- 旧键保留作回滚数据，但新代码不再读写；新键已存在时以新值为准。

INSERT INTO configs(key, value)
SELECT
    'global_proxy_enabled',
    CASE WHEN lower(trim(value)) IN ('true', '1', 'yes', 'on') THEN 'true' ELSE 'false' END
FROM configs
WHERE key = 'mo_proxy_enabled'
ON CONFLICT(key) DO NOTHING;

INSERT INTO configs(key, value)
SELECT 'global_proxy_url', value
FROM configs
WHERE key = 'mo_proxy_url'
ON CONFLICT(key) DO NOTHING;

INSERT INTO configs(key, value)
SELECT 'global_proxy_username', value
FROM configs
WHERE key = 'mo_proxy_username'
ON CONFLICT(key) DO NOTHING;

INSERT INTO configs(key, value)
SELECT 'global_proxy_password', value
FROM configs
WHERE key = 'mo_proxy_password'
ON CONFLICT(key) DO NOTHING;

INSERT INTO configs(key, value)
SELECT
    'mo_use_global_proxy',
    CASE WHEN lower(trim(value)) IN ('true', '1', 'yes', 'on') THEN 'true' ELSE 'false' END
FROM configs
WHERE key = 'mo_proxy_enabled'
ON CONFLICT(key) DO NOTHING;
