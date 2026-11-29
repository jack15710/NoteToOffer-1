// compat.go — PostgreSQL 侧安装的 SQLite 兼容函数（幂等，启动时执行）。
//
// 思路：与其把 30+ 处 datetime()/date()/julianday()/json_* 调用逐条改写，
// 不如在目标库装上同名 SQL 函数，让原 SQL 原样可用。函数名加 sqlite_ 前缀的
// 只由重写器生成；json_extract/json_valid/json_set/json_group_object 与 SQLite 同名。
//
// 时间语义：本库时间列全是 TEXT（Go 写 RFC3339 UTC）。sqlite_ts() 对带时区的串
// 归一到 UTC，对日期/朴素时间按 UTC 解释（不随会话 TimeZone 平移），
// 因此 date('now','localtime','-7 day') 等表达式在 UTC 容器里结果稳定。
package pgcompat

// CompatDDL 幂等安装兼容函数/聚合。整段以 -- pgcompat:raw 开头，重写器原样放行。
const CompatDDL = `-- pgcompat:raw
CREATE OR REPLACE FUNCTION sqlite_ts(txt text) RETURNS timestamp
LANGUAGE plpgsql IMMUTABLE AS $pp$
BEGIN
  IF txt IS NULL OR btrim(txt) = '' THEN RETURN NULL; END IF;
  BEGIN
    -- 纯日期 'YYYY-MM-DD'：直接当作 UTC 日期（注意 "-17" 不能误判成时区偏移）。
    IF txt ~ '^\s*[0-9]{4}-[0-9]{2}-[0-9]{2}\s*$' THEN
      RETURN txt::timestamp;
    END IF;
    -- 带时区的日期时间（RFC3339 '...Z' / '+08:00' / ' 09:00:00+08'）→ 归一到 UTC；
    IF txt ~ '(T|[0-9]:[0-9]{2})' AND txt ~* '(Z|[+-][0-9]{2}(:[0-9]{2})?)\s*$' THEN
      RETURN (txt::timestamptz) AT TIME ZONE 'UTC';
    END IF;
    -- 朴素时间（无时区）：按 UTC 解释，不做会话时区平移。
    RETURN txt::timestamp;
  EXCEPTION WHEN others THEN
    RETURN NULL;
  END;
END
$pp$;

CREATE OR REPLACE FUNCTION sqlite_datetime(txt text) RETURNS text
LANGUAGE sql IMMUTABLE AS $pp$
SELECT to_char(sqlite_ts(txt), 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
$pp$;

CREATE OR REPLACE FUNCTION sqlite_date(txt text) RETURNS text
LANGUAGE sql IMMUTABLE AS $pp$
SELECT to_char(sqlite_ts(txt), 'YYYY-MM-DD')
$pp$;

CREATE OR REPLACE FUNCTION sqlite_datetime_mod(ts_txt text, mod_txt text) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS $pp$
DECLARE ts timestamp; m text;
BEGIN
  ts := sqlite_ts(ts_txt);
  IF ts IS NULL THEN RETURN NULL; END IF;
  m := btrim(lower(coalesce(mod_txt, '')));
  IF m = '' OR m = 'localtime' OR m = 'utc' THEN
    RETURN to_char(ts, 'YYYY-MM-DD"T"HH24:MI:SS"Z"');
  END IF;
  BEGIN
    ts := ts + m::interval;
  EXCEPTION WHEN others THEN
    RAISE EXCEPTION 'sqlite_datetime_mod: unsupported date modifier %', mod_txt;
  END;
  RETURN to_char(ts, 'YYYY-MM-DD"T"HH24:MI:SS"Z"');
END
$pp$;

CREATE OR REPLACE FUNCTION sqlite_date_mod(ts_txt text, mod_txt text) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS $pp$
DECLARE ts timestamp; m text;
BEGIN
  ts := sqlite_ts(ts_txt);
  IF ts IS NULL THEN RETURN NULL; END IF;
  m := btrim(lower(coalesce(mod_txt, '')));
  IF m = '' OR m = 'localtime' OR m = 'utc' THEN
    RETURN to_char(ts, 'YYYY-MM-DD');
  END IF;
  BEGIN
    ts := ts + m::interval;
  EXCEPTION WHEN others THEN
    RAISE EXCEPTION 'sqlite_date_mod: unsupported date modifier %', mod_txt;
  END;
  RETURN to_char(ts, 'YYYY-MM-DD');
END
$pp$;

CREATE OR REPLACE FUNCTION sqlite_julianday(txt text) RETURNS double precision
LANGUAGE sql IMMUTABLE AS $pp$
SELECT EXTRACT(EPOCH FROM sqlite_ts(txt)) / 86400.0 + 2440587.5
$pp$;

CREATE OR REPLACE FUNCTION json_extract(txt text, path text) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS $pp$
DECLARE j jsonb; p text;
BEGIN
  IF txt IS NULL OR btrim(txt) = '' THEN RETURN NULL; END IF;
  BEGIN
    j := txt::jsonb;
  EXCEPTION WHEN others THEN
    RETURN NULL;
  END;
  p := btrim(coalesce(path, ''));
  IF left(p, 1) = '$' THEN p := substr(p, 2); END IF;
  IF left(p, 1) = '.' THEN p := substr(p, 2); END IF;
  IF p = '' THEN RETURN j::text; END IF;
  IF strpos(p, '[') > 0 THEN
    RAISE EXCEPTION 'json_extract: array paths are not supported by the PostgreSQL compatibility shim (path=%)', path;
  END IF;
  RETURN j #>> string_to_array(p, '.');
END
$pp$;

CREATE OR REPLACE FUNCTION json_valid(txt text) RETURNS boolean
LANGUAGE plpgsql IMMUTABLE AS $pp$
BEGIN
  IF txt IS NULL THEN RETURN false; END IF;
  BEGIN
    PERFORM txt::jsonb;
    RETURN true;
  EXCEPTION WHEN others THEN
    RETURN false;
  END;
END
$pp$;

CREATE OR REPLACE FUNCTION json_array_length(txt text) RETURNS bigint
LANGUAGE plpgsql IMMUTABLE AS $pp$
DECLARE j jsonb;
BEGIN
  IF txt IS NULL OR btrim(txt) = '' THEN RETURN 0; END IF;
  BEGIN
    j := txt::jsonb;
  EXCEPTION WHEN others THEN
    RETURN 0;
  END;
  IF jsonb_typeof(j) = 'array' THEN
    RETURN jsonb_array_length(j);
  END IF;
  RETURN 0;
END
$pp$;

CREATE OR REPLACE FUNCTION json_set(txt text, path text, val double precision) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS $pp$
DECLARE j jsonb; p text;
BEGIN
  p := btrim(coalesce(path, ''));
  IF left(p, 1) = '$' THEN p := substr(p, 2); END IF;
  IF left(p, 1) = '.' THEN p := substr(p, 2); END IF;
  IF p = '' THEN
    RAISE EXCEPTION 'json_set: empty JSON path';
  END IF;
  IF strpos(p, '[') > 0 THEN
    RAISE EXCEPTION 'json_set: array paths are not supported by the PostgreSQL compatibility shim (path=%)', path;
  END IF;
  IF txt IS NULL OR btrim(txt) = '' THEN
    j := '{}'::jsonb;
  ELSE
    BEGIN
      j := txt::jsonb;
    EXCEPTION WHEN others THEN
      j := '{}'::jsonb;
    END;
  END IF;
  IF jsonb_typeof(j) <> 'object' THEN
    j := '{}'::jsonb;
  END IF;
  RETURN jsonb_set(j, string_to_array(p, '.'), to_jsonb(val), true)::text;
END
$pp$;

CREATE OR REPLACE FUNCTION pgcompat_json_group_object_sfunc(state jsonb, k text, v bigint) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $pp$
SELECT coalesce(state, '{}'::jsonb) || jsonb_build_object(k, v)
$pp$;

CREATE OR REPLACE FUNCTION pgcompat_json_group_object_final(state jsonb) RETURNS text
LANGUAGE sql IMMUTABLE AS $pp$
SELECT state::text
$pp$;

DROP AGGREGATE IF EXISTS json_group_object(text, bigint);
CREATE AGGREGATE json_group_object(text, bigint) (
  SFUNC = pgcompat_json_group_object_sfunc,
  STYPE = jsonb,
  FINALFUNC = pgcompat_json_group_object_final,
  INITCOND = '{}'
);
`
