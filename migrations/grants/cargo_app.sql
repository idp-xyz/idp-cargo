-- What the application role cargo_app may do (V2.197): the one source of the grants, for CI, the local databases
-- (tools/localpg/localpg.sh grants) and every deployment. Run it after the migrations, at every release, as the
-- role that ran them:
--
--   psql "$IDP_CARGO_MIGRATOR_DSN" -v ON_ERROR_STOP=1 -f migrations/grants/cargo_app.sql
--
-- It names no database and can be run again, on a live system too: it is one transaction (its own BEGIN and COMMIT), so
-- that the application never sees the rights between a REVOKE and its GRANT, and a run that stops changes nothing. A role
-- it creates has no password: set one before the first start (\password cargo_app), kept in the deployment's secrets. It
-- refuses a cargo_app that is a superuser, bypasses row security, may replicate or create roles or databases, is a member
-- of another role or owns a table: row security would then keep no tenant apart. A right this file drops later needs a
-- REVOKE here, or a live database keeps it.
BEGIN;
DO $role$ DECLARE r record; BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='cargo_app') THEN
    CREATE ROLE cargo_app LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
  END IF;
  SELECT rolsuper, rolbypassrls, rolcreaterole, rolcreatedb, rolreplication INTO r FROM pg_roles WHERE rolname='cargo_app';
  IF r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication THEN
    RAISE EXCEPTION 'cargo_app must be no superuser, bypass no row security, replicate nothing and create no role or database';
  END IF;
  IF EXISTS (SELECT 1 FROM pg_auth_members WHERE member = 'cargo_app'::regrole) THEN
    RAISE EXCEPTION 'cargo_app must be a member of no other role';
  END IF;
  IF EXISTS (SELECT 1 FROM pg_class WHERE relowner = 'cargo_app'::regrole) THEN
    RAISE EXCEPTION 'cargo_app must own no table: the migrator''s role owns them';
  END IF;
  EXECUTE format('GRANT CONNECT ON DATABASE %I TO cargo_app', current_database());
END $role$;
GRANT USAGE ON SCHEMA cargo_org,cargo_rate,cargo_com,cargo_ful,cargo_phy,cargo_book,cargo_air,cargo_sea,cargo_doc,cargo_fin,cargo_evt,cargo_cus,cargo_platform,bento,cargo_ref TO cargo_app;
GRANT SELECT ON ALL TABLES IN SCHEMA cargo_ref TO cargo_app;
GRANT SELECT ON ALL TABLES IN SCHEMA cargo_org TO cargo_app;
DO $role_grant$ DECLARE tab text; BEGIN
  FOR tab IN SELECT tablename FROM pg_tables
    WHERE schemaname='cargo_org' AND tablename <> 'reference_code_edition' AND tablename NOT LIKE 'party\_address%' AND tablename NOT LIKE 'party\_contact%' AND tablename <> 'party_identifier' AND tablename NOT LIKE 'contact\_transfer%' AND tablename NOT LIKE 'carrier\_uld\_spec%' LOOP
    EXECUTE format('GRANT INSERT,UPDATE,DELETE ON cargo_org.%I TO cargo_app',tab);
  END LOOP;
END $role_grant$;
GRANT INSERT,UPDATE ON cargo_org.party_address_book,cargo_org.party_address,cargo_org.party_contact TO cargo_app;
GRANT INSERT ON cargo_org.party_address_book_change,cargo_org.party_address_version,cargo_org.party_address_default,cargo_org.party_contact_version,cargo_org.party_contact_default TO cargo_app;
GRANT UPDATE (name,phone,mobile,email,erased) ON cargo_org.party_contact_version TO cargo_app;
GRANT INSERT ON cargo_org.party_identifier TO cargo_app;
GRANT INSERT ON cargo_org.carrier_uld_spec,cargo_org.carrier_uld_spec_version,cargo_org.carrier_uld_spec_figure,cargo_org.carrier_uld_spec_decision TO cargo_app;
GRANT UPDATE (revision) ON cargo_org.carrier_uld_spec TO cargo_app;
GRANT INSERT ON cargo_org.party_contact_consent,cargo_org.party_contact_access TO cargo_app;
GRANT DELETE ON cargo_org.party_contact_access,cargo_org.contact_transfer_reservation TO cargo_app;
GRANT UPDATE (retired_by,retired_at,retire_reason,retired_revision) ON cargo_org.party_identifier TO cargo_app;
GRANT INSERT ON cargo_org.contact_transfer_register,cargo_org.contact_transfer_dispatch,cargo_org.contact_transfer_reservation,cargo_org.contact_transfer_safeguard,cargo_org.contact_transfer_outcome,cargo_org.contact_transfer_purge TO cargo_app;
GRANT UPDATE (revision) ON cargo_org.contact_transfer_register TO cargo_app;
GRANT UPDATE (released_by,released_at,release_entered_at) ON cargo_org.contact_transfer_reservation TO cargo_app;
GRANT SELECT,INSERT ON cargo_rate.quote TO cargo_app;
REVOKE UPDATE ON cargo_rate.quote FROM cargo_app;
GRANT UPDATE (status,approved_by,approved_at,approval_reason_ref,self_approved,accepted_by,accepted_at,accepted_recorded_at,acceptance_evidence_kind,acceptance_evidence_ref,accepted_customer_revision,expired_at,revision,updated_at) ON cargo_rate.quote TO cargo_app;
GRANT SELECT,INSERT ON cargo_rate.quote_line,cargo_rate.quote_exchange_rate,cargo_rate.command_receipt TO cargo_app;
GRANT SELECT ON cargo_rate.charge_code_starter TO cargo_app;
GRANT SELECT,INSERT ON cargo_rate.charge_code_version,cargo_rate.rate_card,cargo_rate.rate_card_version,cargo_rate.rate_snapshot,cargo_rate.rate_snapshot_candidate,cargo_rate.rate_snapshot_line TO cargo_app;
GRANT UPDATE (revision,updated_at) ON cargo_rate.rate_card TO cargo_app;
GRANT UPDATE (status,preparers,prepared_at,published_by,published_at,approved_by,self_approved,withdrawn_by,withdrawn_at,withdraw_reason) ON cargo_rate.rate_card_version TO cargo_app;
GRANT SELECT,INSERT,DELETE ON cargo_rate.rate_entry,cargo_rate.rate_line,cargo_rate.rate_break TO cargo_app;
GRANT SELECT,INSERT ON cargo_rate.pricing_basis,cargo_rate.pricing_basis_line,cargo_rate.pricing_basis_gap TO cargo_app;
GRANT SELECT,INSERT ON cargo_rate.quote_agreement_check TO cargo_app;
GRANT SELECT,INSERT,UPDATE ON cargo_com.customer_order TO cargo_app;
GRANT SELECT,INSERT ON cargo_com.order_line,cargo_com.order_line_amendment,cargo_com.order_policy,cargo_com.fulfillment_obligation,cargo_com.command_receipt TO cargo_app;
GRANT SELECT,INSERT ON cargo_com.obligation_reservation TO cargo_app;
GRANT UPDATE (released_by,released_at) ON cargo_com.obligation_reservation TO cargo_app;
GRANT SELECT,INSERT ON cargo_com.order_transport,cargo_com.order_party,cargo_com.order_party_contact TO cargo_app;
GRANT UPDATE (name,phone,mobile,email,erased) ON cargo_com.order_party_contact TO cargo_app;
GRANT SELECT,INSERT ON cargo_com.order_contact_retention,cargo_com.order_contact_erasure TO cargo_app;
GRANT SELECT,INSERT ON cargo_com.order_contact_access TO cargo_app;
GRANT DELETE ON cargo_com.order_contact_access TO cargo_app;
GRANT SELECT,INSERT ON cargo_com.order_party_lock TO cargo_app;
GRANT SELECT,INSERT ON cargo_com.order_export_customs TO cargo_app;
GRANT UPDATE (released_by,released_at,release_entered_at) ON cargo_com.order_party_lock TO cargo_app;
GRANT SELECT,INSERT,UPDATE ON cargo_ful.shipment TO cargo_app;
GRANT SELECT,INSERT ON cargo_ful.shipment_obligation,cargo_ful.shipment_plan_version,cargo_ful.shipment_plan_confirmation,cargo_ful.command_receipt TO cargo_app;
GRANT UPDATE (released_by,released_at) ON cargo_ful.shipment_obligation TO cargo_app;
GRANT SELECT,INSERT ON cargo_ful.shipment_consol_attachment TO cargo_app;
GRANT SELECT,INSERT ON cargo_ful.shipment_load_evidence,cargo_ful.shipment_load_evidence_screening,cargo_ful.shipment_load_evidence_stuffing TO cargo_app;
GRANT SELECT,INSERT ON cargo_ful.shipment_capacity_link,cargo_ful.shipment_capacity_link_leg,cargo_ful.shipment_date_answer TO cargo_app;
GRANT SELECT,INSERT ON cargo_ful.execution_operation,cargo_ful.execution_operation_shipment,cargo_ful.execution_operation_step TO cargo_app;
GRANT UPDATE (state,abandoned_by,abandon_reason,abandoned_at,abandon_entered_at,abandoned_on_behalf,revision,updated_at) ON cargo_ful.execution_operation TO cargo_app;
GRANT UPDATE (state,attempt,command_id,payload,issued_by,issued_at,refusal,changed_at,entered_at) ON cargo_ful.execution_operation_step TO cargo_app;
GRANT SELECT,INSERT ON cargo_ful.shipment_load_evidence_flight TO cargo_app;
GRANT SELECT,INSERT ON cargo_ful.shipment_load_evidence_uld TO cargo_app;
GRANT UPDATE (ended_by,ended_at,end_reason,end_entered_at) ON cargo_ful.shipment_consol_attachment TO cargo_app;
GRANT SELECT,INSERT,UPDATE ON cargo_phy.consolidation,cargo_phy.consol_membership TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.consolidation_version,cargo_phy.membership_entry,cargo_phy.membership_entry_part,cargo_phy.command_receipt TO cargo_app;
GRANT UPDATE (end_kind,end_reason,end_text,ended_by,ended_at,end_entered_at,successor_no,end_rework_execution_id,end_rework_no) ON cargo_phy.membership_entry TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.planned_load_unit TO cargo_app;
GRANT UPDATE (status,remove_reason,removed_by,removed_at,remove_entered_at) ON cargo_phy.planned_load_unit TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.cargo_lot,cargo_phy.receipt_line,cargo_phy.measurement_version,cargo_phy.measurement_package_group,cargo_phy.screening_result,cargo_phy.cargo_discrepancy,cargo_phy.load_execution,cargo_phy.load_line,cargo_phy.reversal_line,cargo_phy.hold_entry,cargo_phy.carrier_load_evidence,cargo_phy.loading_discrepancy TO cargo_app;
GRANT UPDATE (state,expected_ful_revision,expected_plan_version,expected_packs,expected_weight_unit,expected_gross_weight,expected_volume_unit,expected_volume,completed_by,completed_at,completed_entered_at,closed_by,closed_at,closed_entered_at,revision,updated_at) ON cargo_phy.cargo_lot TO cargo_app;
GRANT UPDATE (resolution,resolution_reference,resolution_text,resolved_by,resolved_at,resolution_entered_at) ON cargo_phy.cargo_discrepancy,cargo_phy.loading_discrepancy TO cargo_app;
GRANT UPDATE (state,started_by,started_at,started_entered_at,closed_by,closed_at,closed_entered_at,close_evidence_source,close_evidence_reference,close_evidence_sha256,close_evidence_occurred_at,cancelled_by,cancelled_at,cancelled_entered_at,cancel_reason,revision,updated_at) ON cargo_phy.load_execution TO cargo_app;
GRANT UPDATE (release_evidence_source,release_evidence_reference,release_evidence_sha256,release_evidence_occurred_at,released_by,released_at,release_entered_at) ON cargo_phy.hold_entry TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.stuffing_rework,cargo_phy.cargo_lot_reopen TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.lot_transfer TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.lot_condition_change TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.lot_transfer_condition,cargo_phy.load_line_condition TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.dangerous_goods_record TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.reversal_line_condition,cargo_phy.load_line_correction TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.load_line_allotment TO cargo_app;
GRANT UPDATE (reviewed_by,reviewed_at,review_entered_at,rejected,review_note) ON cargo_phy.load_line_correction TO cargo_app;
GRANT UPDATE (reviewed_by,reviewed_at,review_entered_at,rejected,review_note,claim_decision,claim_reference,claim_note,claim_by,claim_at,claim_entered_at) ON cargo_phy.lot_condition_change TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.settings_change,cargo_phy.settings_change_entry,cargo_phy.settings_approval,cargo_phy.settings_cancellation TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.planned_load_unit_figure TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.build_up_uld,cargo_phy.build_up_check,cargo_phy.build_up_weighing,cargo_phy.build_up_completion,cargo_phy.build_up_reopen TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.build_up_unload_weighing TO cargo_app;
GRANT UPDATE (accepted_by,accepted_at,accept_entered_at,accept_reason) ON cargo_phy.build_up_weighing,cargo_phy.build_up_unload_weighing TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.planned_load_unit_assignment,cargo_phy.load_plan_confirmation,cargo_phy.load_plan_confirmation_line,cargo_phy.load_plan_confirmation_uld,cargo_phy.load_plan_confirmation_house,cargo_phy.load_plan_confirmation_lot TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.build_up_handover,cargo_phy.build_up_takeback TO cargo_app;
GRANT SELECT,INSERT ON cargo_phy.build_up_reweighing TO cargo_app;
GRANT UPDATE (accepted_by,accepted_at,accept_entered_at,accept_reason) ON cargo_phy.build_up_reweighing TO cargo_app;
GRANT UPDATE (ended_kind,ended_by,ended_at,ended_entered_at,new_seal_reference) ON cargo_phy.stuffing_rework TO cargo_app;
GRANT SELECT,INSERT ON ALL TABLES IN SCHEMA cargo_book TO cargo_app;
GRANT UPDATE (status,current_request_version,current_capacity_version,consumer_id,withdraw_reason,withdrawn_by,withdrawn_at,revision,updated_at) ON cargo_book.carrier_booking TO cargo_app;
GRANT UPDATE (live) ON cargo_book.carrier_reference TO cargo_app;
GRANT SELECT,INSERT ON ALL TABLES IN SCHEMA cargo_evt TO cargo_app;
GRANT SELECT,INSERT ON ALL TABLES IN SCHEMA cargo_cus TO cargo_app;
GRANT UPDATE (status,cancel_reason,cancelled_by,cancelled_at,revision,updated_at) ON cargo_cus.customs_case TO cargo_app;
GRANT UPDATE (revision,updated_at) ON cargo_cus.export_declaration TO cargo_app;
GRANT UPDATE (status,content,sha256,reason,drafted_by,drafted_at,draft_entered_at,prepared_by,prepared_at,prepared_entered_at) ON cargo_cus.declaration_version TO cargo_app;
GRANT UPDATE (status) ON cargo_cus.filing_submission TO cargo_app;
GRANT UPDATE (level,status,end_reason,revision,updated_at) ON cargo_cus.house_manifest TO cargo_app;
GRANT UPDATE (purpose,status,content,sha256,reason,drafted_by,drafted_at,draft_entered_at,prepared_by,prepared_at,prepared_entered_at) ON cargo_cus.manifest_version TO cargo_app;
GRANT UPDATE (status) ON cargo_cus.manifest_submission TO cargo_app;
GRANT UPDATE (revision) ON cargo_cus.screening_list TO cargo_app;
GRANT UPDATE (status,verified_by,verified_at) ON cargo_cus.screening_list_version TO cargo_app;
GRANT UPDATE (revision,updated_at) ON cargo_cus.screening_case TO cargo_app;
GRANT SELECT,INSERT ON ALL TABLES IN SCHEMA cargo_platform TO cargo_app;
GRANT UPDATE (status,attempts,last_error,last_at) ON cargo_platform.inbox TO cargo_app;
GRANT DELETE ON cargo_platform.read_log TO cargo_app;
GRANT UPDATE (active,secret,secret_command,revision,changed_by,changed_at) ON cargo_platform.inbound_connection TO cargo_app;
GRANT UPDATE (status,attempts,dismissed_by,dismiss_reason,replayed_by,changed_at) ON cargo_platform.inbound_message TO cargo_app;
GRANT UPDATE (outcome,target,reason,changed_at) ON cargo_platform.inbound_event TO cargo_app;
GRANT UPDATE (status,closed_by,closed_at,outcome) ON cargo_platform.personal_data_request TO cargo_app;
GRANT DELETE ON cargo_platform.personal_data_request, cargo_platform.personal_data_request_event TO cargo_app;
GRANT UPDATE (name,roles,last_seen_at) ON cargo_platform.person TO cargo_app;
GRANT DELETE ON cargo_platform.person TO cargo_app;
GRANT SELECT,INSERT ON ALL TABLES IN SCHEMA cargo_air TO cargo_app;
GRANT UPDATE (state,mawb_status,cancel_reason,cancelled_by,cancelled_at,revision,updated_at) ON cargo_air.air_movement TO cargo_app;
GRANT UPDATE (end_kind,ended_by,ended_at,end_entered_at,successor_no) ON cargo_air.house_waybill TO cargo_app;
GRANT UPDATE (next_val,updated_at) ON cargo_air.numbering_sequence TO cargo_app;
GRANT SELECT,INSERT ON ALL TABLES IN SCHEMA cargo_sea TO cargo_app;
GRANT UPDATE (state,cancel_reason,cancelled_by,cancelled_at,revision,updated_at) ON cargo_sea.ocean_movement TO cargo_app;
GRANT UPDATE (status) ON cargo_sea.master_bill TO cargo_app;
GRANT UPDATE (end_kind,ended_by,ended_at,end_entered_at,successor_no) ON cargo_sea.house_bill TO cargo_app;
GRANT UPDATE (status,execution_id,difference_reason,stuffed_by,stuffed_at,stuffed_phy_seal,stuffed_phy_sealed_at,release_reason,released_by,released_at,movement_id,tare_kg,max_gross_kg,plate_source,revision,updated_at) ON cargo_sea.container_visit TO cargo_app;
GRANT UPDATE (response,response_source,responded_at,response_by,response_entered_at) ON cargo_sea.vgm_assertion TO cargo_app;
REVOKE SELECT ON cargo_sea.vgm_signatory FROM cargo_app;
REVOKE SELECT, INSERT, DELETE ON cargo_sea.vgm_signatory_access FROM cargo_app;
GRANT EXECUTE ON FUNCTION cargo_sea.list_vgm_signatory_access(text, integer) TO cargo_app;
GRANT EXECUTE ON FUNCTION cargo_sea.purge_vgm_signatory_access(integer) TO cargo_app;
GRANT EXECUTE ON FUNCTION cargo_sea.log_vgm_signatory_read(text, integer, text, text) TO cargo_app;
GRANT EXECUTE ON FUNCTION cargo_sea.read_logged_vgm_signatory(uuid) TO cargo_app;
GRANT EXECUTE ON FUNCTION cargo_sea.vgm_signatory_count(text) TO cargo_app;
GRANT EXECUTE ON FUNCTION cargo_sea.log_vgm_signatory_search(text[], text) TO cargo_app;
GRANT EXECUTE ON FUNCTION cargo_sea.found_vgm_signatories(uuid) TO cargo_app;
GRANT UPDATE (next_val,updated_at) ON cargo_sea.numbering_sequence TO cargo_app;
GRANT SELECT,INSERT ON ALL TABLES IN SCHEMA cargo_doc TO cargo_app;
GRANT UPDATE (state,cancel_reason,cancelled_by,cancelled_at,movement_id,consolidation_id,revision,updated_at) ON cargo_doc.transport_document TO cargo_app;
GRANT UPDATE (withdrawn_by,withdrawn_at,withdraw_reason,withdraw_entered_at,revision) ON cargo_doc.issuance_authority TO cargo_app;
GRANT UPDATE (state,revision,updated_at) ON cargo_doc.document_dispatch TO cargo_app;
GRANT DELETE ON cargo_doc.dispatch_contact TO cargo_app;
GRANT UPDATE (state,verified_by,verified_at,verify_entered_at,cancel_reason,cancelled_by,cancelled_at,revision,updated_at) ON cargo_doc.carrier_document TO cargo_app;
GRANT UPDATE (status,close_reason,closed_by,closed_at,revision,updated_at) ON cargo_doc.release_case TO cargo_app;
GRANT UPDATE (status) ON cargo_doc.release_sending TO cargo_app;
GRANT SELECT,INSERT ON ALL TABLES IN SCHEMA cargo_fin TO cargo_app;
GRANT UPDATE (state,closed_by,closed_at) ON cargo_fin.accounting_period TO cargo_app;
GRANT UPDATE (revision) ON cargo_fin.finance_policy TO cargo_app;
GRANT UPDATE (valid_until,ended_by,ended_at,end_reason,end_entered_at) ON cargo_fin.exchange_rate_entry TO cargo_app;
GRANT UPDATE (state,cancel_reason,cancelled_by,cancelled_at,cancel_entered_at,revision,updated_at) ON cargo_fin.freight_job TO cargo_app;
GRANT UPDATE (live) ON cargo_fin.job_basis TO cargo_app;
GRANT UPDATE (state,revision,updated_at) ON cargo_fin.consol_cost_pool TO cargo_app;
GRANT UPDATE (state,revision,updated_at) ON cargo_fin.credit_account TO cargo_app;
GRANT UPDATE (released_by,released_at,release_reason,release_entered_at) ON cargo_fin.credit_hold TO cargo_app;
GRANT UPDATE (state) ON cargo_fin.debtor_invoice TO cargo_app;
GRANT UPDATE (next_val,updated_at) ON cargo_fin.numbering_sequence TO cargo_app;
GRANT UPDATE (state,cancel_reason,cancelled_by,cancelled_on,cancelled_at,cancel_entered_at,revision,updated_at) ON cargo_fin.debtor_receipt TO cargo_app;
GRANT UPDATE (reversed_by,reverse_reason,reversed_on,reversed_at,reverse_entered_at) ON cargo_fin.debtor_receipt_allocation TO cargo_app;
GRANT UPDATE (state,matched_by,matched_at,match_entered_at,approval_required,threshold_no,approved_by,approval_reason,self_approved,approved_at,approval_entered_at,cancel_reason,cancelled_by,cancelled_at,cancel_entered_at,revision,updated_at,cancel_kind,correction_document_kind,correction_document_no) ON cargo_fin.creditor_invoice TO cargo_app;
GRANT UPDATE (resolved_by,resolve_reason,resolved_at,resolve_entered_at) ON cargo_fin.creditor_invoice_dispute TO cargo_app;
GRANT UPDATE (reopened_by,reopen_reason,reopened_at,reopen_entered_at) ON cargo_fin.consol_cost_pool_closure TO cargo_app;
GRANT UPDATE (confirmed_by,confirmed_at,confirm_entered_at) ON cargo_fin.pool_cost_release_request TO cargo_app;
GRANT UPDATE (state,cancel_reason,cancelled_by,cancelled_on,cancelled_at,cancel_entered_at,revision,updated_at) ON cargo_fin.creditor_payment TO cargo_app;
GRANT UPDATE (reversed_by,reverse_reason,reversed_on,reversed_at,reverse_entered_at) ON cargo_fin.creditor_payment_allocation TO cargo_app;
GRANT UPDATE (state,issued_number,issued_on,issued_evidence_ref,issued_by,issued_at,issued_entered_at,failed_reason,failed_by,failed_at,failed_entered_at,red_number,red_on,red_evidence_ref,red_confirmation_ref,red_reason,red_by,red_at,red_entered_at,revision,updated_at) ON cargo_fin.fapiao_record TO cargo_app;
GRANT UPDATE (released) ON cargo_fin.fapiao_covered_note TO cargo_app;
GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA bento TO cargo_app;
GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA bento TO cargo_app;
COMMIT;
