-- RBAC 旧版权限表（authorities / role_authorities）安全下线脚本
-- 注意：请在执行前先运行 /opt/paper/scripts/backup_postgres.sh 完成数据库全量备份！
-- 验证命令示例：
--   /opt/paper/scripts/backup_postgres.sh && psql -h 127.0.0.1 -U postgres -d paper_checker -v ON_ERROR_STOP=1 -f /opt/paper/scripts/decommission_legacy_rbac.sql

BEGIN;

DO $$
DECLARE
    has_permissions BOOLEAN;
    has_role_permissions BOOLEAN;
    has_authorities BOOLEAN;
    has_role_authorities BOOLEAN;
    unmigrated_codes BIGINT := 0;
    orphan_mappings BIGINT := 0;
BEGIN
    SELECT EXISTS (
        SELECT 1 FROM information_schema.tables
        WHERE table_schema = 'public' AND table_name = 'permissions'
    ) INTO has_permissions;

    SELECT EXISTS (
        SELECT 1 FROM information_schema.tables
        WHERE table_schema = 'public' AND table_name = 'role_permissions'
    ) INTO has_role_permissions;

    IF NOT (has_permissions AND has_role_permissions) THEN
        RAISE EXCEPTION 'Abort: canonical RBAC tables (permissions / role_permissions) do not exist';
    END IF;

    SELECT EXISTS (
        SELECT 1 FROM information_schema.tables
        WHERE table_schema = 'public' AND table_name = 'authorities'
    ) INTO has_authorities;

    SELECT EXISTS (
        SELECT 1 FROM information_schema.tables
        WHERE table_schema = 'public' AND table_name = 'role_authorities'
    ) INTO has_role_authorities;

    IF has_authorities THEN
        SELECT COUNT(*) INTO unmigrated_codes
        FROM authorities a
        WHERE NOT EXISTS (
            SELECT 1 FROM permissions p WHERE p.code = a.code
        );
        IF unmigrated_codes > 0 THEN
            RAISE EXCEPTION 'Abort: % codes in authorities have not been migrated to permissions', unmigrated_codes;
        END IF;
    END IF;

    IF has_role_authorities AND has_authorities THEN
        SELECT COUNT(*) INTO orphan_mappings
        FROM role_authorities ra
        JOIN authorities a ON a.id = ra.authority_id
        LEFT JOIN permissions p ON p.code = a.code
        WHERE p.id IS NULL;
        IF orphan_mappings > 0 THEN
            RAISE EXCEPTION 'Abort: % role_authorities mappings are not representable in permissions', orphan_mappings;
        END IF;
    END IF;
END $$;

DROP TABLE IF EXISTS role_authorities;
DROP TABLE IF EXISTS authorities;

COMMIT;
