package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestManifestOrdersContextDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "migrations")
	manifest := filepath.Join(root, "manifest", "contexts.txt")
	write(t, manifest, "# order\nalpha\n\nbeta numbering\n")
	entries, err := readManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0] != (entry{Dir: filepath.Join(root, "alpha")}) || entries[1] != (entry{Dir: filepath.Join(root, "beta"), Numbering: true}) {
		t.Fatalf("entries = %+v", entries)
	}
	for _, bad := range []string{"alpha\nalpha\n", "../org\n", "# nothing\n", "alpha options\n", "alpha numbering numbering\n"} {
		write(t, manifest, bad)
		if _, err := readManifest(manifest); err == nil {
			t.Errorf("manifest %q must be rejected", bad)
		}
	}
}

func TestMigrationFilesCarryTheirContext(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rate")
	write(t, filepath.Join(dir, "000001_rate_quotes.sql"), "SELECT 1;\r\n")
	items, err := loadDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "000001_rate_quotes" || items[0].SQL != "SELECT 1;\n" {
		t.Fatalf("items = %+v", items)
	}
	write(t, filepath.Join(dir, "000002_org_identity.sql"), "SELECT 2;")
	if _, err := loadDirectory(dir); err == nil {
		t.Fatal("a file named for another context must be rejected")
	}
	if _, err := loadDirectory(filepath.Join(t.TempDir(), "org")); err == nil {
		t.Fatal("ORG needs its six original migrations")
	}
}

func TestRepositoryManifestLoads(t *testing.T) {
	entries, err := readManifest(filepath.Join("..", "..", "migrations", "manifest", "contexts.txt"))
	if err != nil {
		t.Fatal(err)
	}
	items, err := load(entries)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range items {
		ids = append(ids, m.ID)
		if (strings.HasPrefix(m.Ledger, "platform:") != strings.Contains(m.ID, ":")) || m.Ledger == "" {
			t.Fatalf("ledger id %q of %q", m.Ledger, m.ID)
		}
	}
	want := []string{"000001_ref_locations", "000002_ref_locations_s1_subset", "000003_ref_equipment", "000004_ref_equipment_s1", "000005_ref_uld_types", "000006_ref_measure_rules", "000007_ref_equipment_s3", "000001_org_identity", "000002_org_roles", "000003_org_merge", "000004_org_audit_reference",
		"000005_org_tenant_rls", "000006_org_receipt_revision", "000007_org_party_address_book", "000008_org_party_identifiers", "000009_org_contact_consent_access", "000010_org_carrier_codes", "000011_org_contact_transfer_register", "000012_org_onboarding", "000013_org_carrier_uld_specs", "000014_org_transfer_outcomes", "000015_org_transfer_purge", "000001_rate_quotes", "000002_rate_quote_v03", "000003_rate_service_level_list", "000004_rate_cards", "000005_rate_pricing_basis", "000006_rate_quote_lines", "000007_rate_agreements", "000001_com_orders",
		"000002_com_obligation_lifecycle", "000003_com_reservation_per_shipment", "000004_com_order_correction_policy_terms", "000005_com_order_status_derived", "000006_com_order_parties", "000007_com_order_closure_contact_retention", "000008_com_contact_consent_access", "000009_com_order_party_lock", "000010_com_agreement_orders", "000011_com_container_mode", "000012_com_order_export_customs",
		"000001_ful_shipments", "000002_ful_shipment_parts", "000003_ful_location_resolution", "000004_ful_consol_attachment", "000005_ful_load_evidence",
		"000006_ful_goods_and_screening", "000007_ful_cost_driver", "000008_ful_container_mode", "000009_ful_stuffing_evidence", "000010_ful_capacity_links", "000011_ful_evidence_flights", "000012_ful_execution_operations", "000013_ful_split_operations", "000014_ful_abandon_on_behalf", "000015_ful_release_booking", "000016_ful_evidence_ulds", "000017_ful_split_target_booking", "000018_ful_operation_request", "000001_phy_consolidation_membership", "000002_phy_cargo_lots_tender", "000003_phy_load_units", "000004_phy_stuffing", "000005_phy_envelope", "000006_phy_cancelled_stuffing", "000007_phy_container_rework", "000008_phy_house_leaves_after_rework", "000009_phy_shut_out_house_leaves", "000010_phy_refresh_after_offload", "000011_phy_settings", "000012_phy_uld_units", "000013_phy_build_up", "000014_phy_load_plan", "000015_phy_uld_handover", "000016_phy_uld_takeback", "000017_phy_off_ulds", "000018_phy_split_house", "000019_phy_lot_transfer", "000020_phy_reopen_reconciliation", "000021_phy_dating_rules", "000022_phy_condition_combinations", "000023_phy_combinations_in_transfers_and_loads", "000024_phy_conditions_on_board", "000025_phy_line_allotments", "000026_phy_measured_before_receipt", "000027_phy_dangerous_goods", "000028_phy_battery_segregation", "000001_book_carrier_bookings", "000002_book_ulds", "000003_book_shared_mawb", "000004_book_route_in_force", "000005_book_request_reference", "000006_book_cancellation_refused",
		"cargo_air:platform_numbering_0001_numbering_sequence", "000001_air_movement_waybills", "000002_air_measured_facts", "000003_air_doc_facts",
		"000004_air_hawb_numbering", "000005_air_booking_lines", "000006_air_house_ulds", "cargo_sea:platform_numbering_0001_numbering_sequence", "000001_sea_ocean_movement_house_bills",
		"000002_sea_container_visits", "000003_sea_vgm", "000004_sea_container_events", "000005_sea_ocean_doc_facts", "000006_sea_facts_after_final", "000007_sea_ocean_carrier_fact", "000008_sea_on_board_date", "000009_sea_final_holds", "000010_sea_stuffed_phy_seal", "000011_sea_container_returns", "000012_sea_settings", "000013_sea_single_administrator", "000014_sea_container_roll", "000015_sea_settings_entry_checks", "000016_sea_find_signatories", "000017_sea_container_plate_correction", "000018_sea_release_movement",
		"000001_doc_transport_documents", "000002_doc_rendering_dispatch", "000003_doc_credit_decision", "000004_doc_house_bill", "000005_doc_originals", "000006_doc_carrier_documents", "000007_doc_cargo_release", "000008_doc_dispatch_unknown", "000009_doc_dispatch_contacts_purge", "000010_doc_release_list", "cargo_fin:platform_numbering_0001_numbering_sequence", "000001_fin_jobs_credit", "000002_fin_billing", "000003_fin_numbering", "000004_fin_returned_estimates", "000005_fin_settlement", "000006_fin_consol_pool", "000007_fin_creditor_invoices", "000008_fin_creditor_payments", "000009_fin_rated_estimates", "000010_fin_quote_reevaluation", "000011_fin_fapiao", "000012_fin_apportionment_used", "000013_fin_container_methods", "000014_fin_revenue_method", "000015_fin_apportionment_preview", "000016_fin_former_share_attribution", "000017_fin_settings", "000018_fin_settings_version", "000019_fin_attribution_defaults", "000020_fin_cost_review", "000021_fin_threshold_approval", "000022_fin_single_administrator", "000023_fin_after_the_fact_review", "000024_fin_container_lines", "000025_fin_share_taken_back", "000026_fin_measure_rule", "000027_fin_settings_entry_checks", "000028_fin_uld_loose_lines", "000029_fin_cost_change_types", "000030_fin_job_close", "000031_fin_posting", "000032_fin_disputed_index", "000033_fin_credit_hold_settings", "000034_fin_receivable_lists", "000035_fin_payable_lists", "000036_fin_settlement_lists", "000037_fin_posting_list", "000001_evt_evidence", "000002_evt_exception_cases", "000003_evt_checks", "000004_evt_watch", "000005_evt_customs", "000006_evt_house_manifests", "000007_evt_cost_dispute", "000001_cus_capability_cases", "000002_cus_declarations", "000003_cus_receipts", "000004_cus_house_manifests", "000005_cus_screening", "000006_cus_screening_gate", "000007_cus_lists", "000008_cus_receipt_again", "000009_cus_declared_goods", "000001_platform_inbox", "000002_platform_purge_log", "000003_platform_evidence_files", "000004_platform_read_log", "000005_platform_inbound", "000006_platform_personal_data_request", "000007_platform_inbound_booking_replies",
		"000008_platform_personal_data_event_command", "000009_platform_person"}
	if strings.Join(ids, " ") != strings.Join(want, " ") {
		t.Fatalf("migration order = %v, want %v", ids, want)
	}
}
