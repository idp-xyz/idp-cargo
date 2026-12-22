-- IDP-Cargo COM / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Who files the export declaration of an order's shipments (the owner's thirty-third decision 1, V2.148,
-- 验收标准_阶段7_报关与舱单.md 六 V2.148 2): BROKER (we arrange a customs broker, which the order may name), EXPORTER (the
-- customer files it) or NONE (no export declaration). An order that records none has not decided. Every change is a
-- new version with its reason, until the order is cancelled or closed; a transport document's lock on the order's
-- parties does not hold it. Orders recorded before it record none; nothing is converted.
-- Locks: a new table, and triggers on it; nothing else is locked.

CREATE TABLE cargo_com.order_export_customs (
  tenant_id text NOT NULL,
  order_id text NOT NULL,
  version bigint NOT NULL CHECK (version > 0),
  arrangement text NOT NULL CHECK (arrangement IN ('BROKER','EXPORTER','NONE')),
  broker_party_id text CHECK (length(btrim(broker_party_id)) BETWEEN 1 AND 64),
  reason text CHECK (char_length(btrim(reason)) BETWEEN 1 AND 500),
  changed_by text NOT NULL CHECK (length(btrim(changed_by)) > 0),
  changed_at timestamptz NOT NULL,
  entered_at timestamptz NOT NULL,
  PRIMARY KEY (tenant_id, order_id, version),
  FOREIGN KEY (tenant_id, order_id) REFERENCES cargo_com.customer_order (tenant_id, order_id),
  CONSTRAINT order_export_customs_broker CHECK (broker_party_id IS NULL OR arrangement = 'BROKER'),
  CONSTRAINT order_export_customs_reason CHECK (version = 1 OR reason IS NOT NULL)
);

CREATE FUNCTION cargo_com.refuse_export_customs_rewrite() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
  RAISE EXCEPTION 'cargo_com: order_export_customs of order %/% cannot be %d', OLD.tenant_id, OLD.order_id, lower(TG_OP)
    USING ERRCODE = 'restrict_violation', CONSTRAINT = 'order_export_customs_immutable';
END $fn$;
CREATE TRIGGER order_export_customs_immutable BEFORE UPDATE OR DELETE ON cargo_com.order_export_customs
  FOR EACH ROW EXECUTE FUNCTION cargo_com.refuse_export_customs_rewrite();

-- A version follows the last one of its order, and none is added to a cancelled or closed order. The order's row is
-- read FOR SHARE, so a version cannot commit beside a cancellation it did not see; COM's own writers lock the row first
-- (FOR NO KEY UPDATE) and update its revision, so they follow one another.
CREATE FUNCTION cargo_com.check_export_customs_version() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  order_status text;
  last_version bigint;
BEGIN
  SELECT status INTO order_status FROM cargo_com.customer_order WHERE tenant_id = NEW.tenant_id AND order_id = NEW.order_id FOR SHARE;
  IF order_status IN ('CANCELLED','CLOSED') THEN
    RAISE EXCEPTION 'cargo_com: order %/% is %; its export customs arrangement no longer changes', NEW.tenant_id, NEW.order_id, lower(order_status)
      USING ERRCODE = 'restrict_violation', CONSTRAINT = 'order_export_customs_order_open';
  END IF;
  SELECT max(version) INTO last_version FROM cargo_com.order_export_customs WHERE tenant_id = NEW.tenant_id AND order_id = NEW.order_id;
  IF NEW.version <> coalesce(last_version, 0) + 1 THEN
    RAISE EXCEPTION 'cargo_com: export customs version % of order %/% does not follow version %', NEW.version, NEW.tenant_id, NEW.order_id,
      coalesce(last_version, 0) USING ERRCODE = 'check_violation', CONSTRAINT = 'order_export_customs_next';
  END IF;
  RETURN NEW;
END $fn$;
CREATE TRIGGER order_export_customs_next BEFORE INSERT ON cargo_com.order_export_customs
  FOR EACH ROW EXECUTE FUNCTION cargo_com.check_export_customs_version();

ALTER TABLE cargo_com.order_export_customs ENABLE ROW LEVEL SECURITY;
ALTER TABLE cargo_com.order_export_customs FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cargo_com.order_export_customs USING (tenant_id = current_setting('app.tenant_id', true))
  WITH CHECK (tenant_id = current_setting('app.tenant_id', true));
