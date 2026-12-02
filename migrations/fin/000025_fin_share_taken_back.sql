-- IDP-Cargo FIN V2.113 / PostgreSQL 16. Run only as the migrator role, never at service start.
-- Who bears the cost of offloaded pieces sent on another master (PLAN stage 4, the owner's scenario 2 in
-- 验收标准_阶段4_执行中的异常.md and their decision of 2026-11-26: the sea rules of 2026-11-18 apply).
--   pool_apportionment_share.taken_back: what of the house's pieces taken back from the carrier after the tender (PHY's
--     cost basis, HouseCostBasis.TakenBack) the share had seen when it was divided, measured under the line's method
--     in its unit (pieces, grams of gross or chargeable weight, cubic centimetres); 0 when nothing had been taken back,
--     under any other method, and on every earlier row. A share holds a part for what was taken back since, pending
--     finance's attribution.
-- One column with a constant default (PostgreSQL 16 keeps it in the catalogue: no row is rewritten) and its rule. Only
-- the domain keeps that the figure is what PHY answered, measured under the line's method.
--
-- Locks: ALTER TABLE takes ACCESS EXCLUSIVE on cargo_fin.pool_apportionment_share while it checks the existing rows
-- against the rule (each reads 0).

ALTER TABLE cargo_fin.pool_apportionment_share ADD COLUMN taken_back bigint NOT NULL DEFAULT 0,
  ADD CONSTRAINT pool_apportionment_share_taken_back CHECK (taken_back >= 0 AND (taken_back = 0 OR unit IS NULL OR unit IN ('GRM','CMQ','PCS')));
