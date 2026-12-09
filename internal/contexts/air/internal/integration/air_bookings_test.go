//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
)

// V2.129 (验收标准 八.6a, 八.6b 2, 八.6c 2), on PostgreSQL: BK-2 of C-1 holds BK-1's MAWB with two lines, the second on the
// next day's MU5041. AM-1 links it; SH-2 flies on its second line; BK-2 is not taken off while SH-2 is on it, through AIR or
// past it, nor is BK-1 ever; once SH-2 leaves, BK-2 is taken off.
func TestOneMasterLinksTwoBookingsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	etd := f.at.Add(72 * time.Hour)
	f.w.booking("BK-1", "C-1", "781-12345675", 1, etd)
	f.w.booking("BK-2", "C-1", "781-12345675", 1, etd)
	f.w.mu.Lock()
	bk2 := f.w.bookings["BK-2"]
	bk2.Capacity.Lines = append(bk2.Capacity.Lines, bookapi.CapacityLineView{Line: 2, Legs: []bookapi.CapacityLeg{{Loading: airport("CNPVG", "PVG"),
		Discharge: airport("USJFK", "JFK"), Flight: "MU5041", ETD: etd.Add(24 * time.Hour), ETA: etd.Add(38 * time.Hour)}}})
	f.w.bookings["BK-2"] = bk2
	f.w.mu.Unlock()
	if _, err := f.open("AM-1", "C-1", "BK-1"); err != nil {
		t.Fatal(err)
	}
	link := func(command string, revision int64, booking string) (api.Receipt, error) {
		return f.module.LinkCarrierBooking(ctx, api.LinkCarrierBooking{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", MovementID: "AM-1",
			ExpectedRevision: revision, BookingID: booking, OccurredAt: f.at})
	}
	if _, err := link("link-BK-2", 1, "BK-2"); err != nil {
		t.Fatal(err)
	}
	if m := f.get(t, "AM-1"); len(m.Bookings) != 2 || m.Bookings[1] != "BK-2" {
		t.Fatalf("AM-1 links BK-1 and BK-2: %+v", m.Bookings)
	}
	f.w.plan("SH-1", "C-1", 1)
	f.w.plan("SH-2", "C-1", 1)
	f.w.mu.Lock()
	p := f.w.plans["SH-2"]
	p.CarrierBookingID, p.CarrierCapacityVersion, p.CarrierLine = "BK-2", 1, 2
	f.w.plans["SH-2"] = p
	f.w.mu.Unlock()
	if _, err := f.associate("assoc-1", "AM-1", "SH-1", "SHA0000001", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.associate("assoc-2", "AM-1", "SH-2", "SHA0000002", 3); err != nil {
		t.Fatal(err)
	}
	m := f.get(t, "AM-1")
	var sh2 api.House
	for _, h := range m.Houses {
		if h.ShipmentID == "SH-2" {
			sh2 = h
		}
	}
	if sh2.BookingID != "BK-2" || sh2.Line != 2 {
		t.Fatalf("SH-2 flies on BK-2's second line: %+v", sh2)
	}
	// past AIR (八.6d 2): a house entry on BK-2's version 9, which the movement does not link; BK-2's version 1 linked again
	// with no unlink in between
	cols := `tenant_id,movement_id,entry_no,shipment_id,hawb,ful_revision,plan_version,window_from,window_until,pieces,gross_weight_unit,gross_weight,
        volume_unit,volume,chargeable_grams,chargeable_rule,basis,start_kind,predecessor_no,associated_by,associated_at,entered_at,evidence_version,
        security_status`
	var pgErr *pgconn.PgError
	for name, c := range map[string]struct {
		sqls       []string
		constraint string
	}{
		"a house on a version not linked": {[]string{`INSERT INTO cargo_air.house_waybill (` + cols + `,carrier_booking_id,carrier_capacity_version,
            carrier_line) SELECT ` + cols + `,'BK-2',9,1 FROM (SELECT tenant_id,movement_id,(SELECT max(entry_no)+1 FROM cargo_air.house_waybill
            WHERE tenant_id=$1 AND movement_id='AM-1') AS entry_no,'SH-9' AS shipment_id,'SHA0000009' AS hawb,ful_revision,plan_version,window_from,
            window_until,pieces,gross_weight_unit,gross_weight,volume_unit,volume,chargeable_grams,chargeable_rule,basis,start_kind,predecessor_no,
            associated_by,associated_at,entered_at,evidence_version,security_status FROM cargo_air.house_waybill WHERE tenant_id=$1 AND movement_id='AM-1'
            AND shipment_id='SH-1') x`}, "23514 house_waybill_carrier_line_linked"},
		"a version linked again with no unlink": {[]string{`INSERT INTO cargo_air.booking_link (tenant_id,movement_id,link_no,booking_id,booking_revision,
            capacity_version,linked_by,linked_at,entered_at) SELECT $1,'AM-1',max(link_no)+1,'BK-2',3,1,'ops-1',now(),now() FROM cargo_air.booking_link
            WHERE tenant_id=$1 AND movement_id='AM-1'`, `INSERT INTO cargo_air.flight_segment (tenant_id,movement_id,link_no,line_no,segment_no,flight,
            from_code,from_iata,to_code,to_iata,etd) SELECT $1,'AM-1',max(link_no),1,1,'MU587','CNPVG','PVG','USJFK','JFK',now() FROM cargo_air.booking_link
            WHERE tenant_id=$1 AND movement_id='AM-1'`}, "23514 booking_link_order"},
		"a ULD added to a house later (V2.130)": {[]string{`INSERT INTO cargo_air.house_waybill_uld (tenant_id,movement_id,entry_no,uld_no,execution_id,
            uld_number,tare_kg,nets_kg,gross_kg,cargo_kg,chargeable_kg,weight_covers,uld_pieces,house_pieces,house_weight) SELECT tenant_id,movement_id,
            entry_no,1,'X-1','PMC12345MU',110,10,500,380,380,true,6,1,0 FROM cargo_air.house_waybill WHERE tenant_id=$1 AND movement_id='AM-1'
            AND shipment_id='SH-1'`}, "23514 house_waybill_uld_with_entry"},
		"a ULD's house share above its pieces (V2.132)": {[]string{fmt.Sprintf(`INSERT INTO cargo_air.house_waybill_uld (tenant_id,movement_id,entry_no,uld_no,execution_id,
            uld_number,tare_kg,nets_kg,gross_kg,cargo_kg,chargeable_kg,weight_covers,uld_pieces,house_pieces,house_weight_unit,house_weight) SELECT tenant_id,
            movement_id,entry_no,1,'X-1','PMC12345MU',110,10,500,380,380,true,%s FROM cargo_air.house_waybill WHERE tenant_id=$1 AND movement_id='AM-1'
            AND shipment_id='SH-1'`, "6,7,NULL,0")}, "23514 house_waybill_uld_pieces"},
		"a ULD's house weight with no unit (V2.132)": {[]string{fmt.Sprintf(`INSERT INTO cargo_air.house_waybill_uld (tenant_id,movement_id,entry_no,uld_no,execution_id,
            uld_number,tare_kg,nets_kg,gross_kg,cargo_kg,chargeable_kg,weight_covers,uld_pieces,house_pieces,house_weight_unit,house_weight) SELECT tenant_id,
            movement_id,entry_no,1,'X-1','PMC12345MU',110,10,500,380,380,true,%s FROM cargo_air.house_waybill WHERE tenant_id=$1 AND movement_id='AM-1'
            AND shipment_id='SH-1'`, "6,1,NULL,50")}, "23514 house_waybill_uld_weight"},
		"a flight segment added to a link later": {[]string{`INSERT INTO cargo_air.flight_segment (tenant_id,movement_id,link_no,line_no,segment_no,
            flight,from_code,from_iata,to_code,to_iata,etd) SELECT $1,'AM-1',max(link_no),1,9,'MU999','CNPVG','PVG','USJFK','JFK',now()
            FROM cargo_air.booking_link WHERE tenant_id=$1 AND movement_id='AM-1'`}, "23514 flight_segment_with_link"},
	} {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range c.sqls {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != c.constraint {
			t.Fatalf("%s past AIR: %v", name, err)
		}
	}
	// V2.134 (the audit of V2.132, check 25; V2.124 M1): a house's ULDs are written with its live entry, and an entry ended
	// in the same transaction is not live at commit. SH-8, a copy of SH-1's entry on tendered measures, with a ULD row:
	// refused when the entry is ended before the commit; checked at once and rolled back when it is not.
	sh8 := []string{`INSERT INTO cargo_air.house_waybill (` + cols + `,carrier_booking_id,carrier_capacity_version,carrier_line) SELECT tenant_id,movement_id,
        (SELECT max(entry_no)+1 FROM cargo_air.house_waybill WHERE tenant_id=$1 AND movement_id='AM-1'),'SH-8','SHA0000008',ful_revision,plan_version,
        window_from,window_until,pieces,gross_weight_unit,gross_weight,volume_unit,volume,chargeable_grams,chargeable_rule,'TENDERED',start_kind,predecessor_no,
        associated_by,associated_at,entered_at,greatest(evidence_version,1),security_status,carrier_booking_id,carrier_capacity_version,carrier_line
        FROM cargo_air.house_waybill WHERE tenant_id=$1 AND movement_id='AM-1' AND shipment_id='SH-1' AND ended_at IS NULL`,
		`INSERT INTO cargo_air.house_waybill_uld (tenant_id,movement_id,entry_no,uld_no,execution_id,uld_number,tare_kg,nets_kg,gross_kg,cargo_kg,
        chargeable_kg,weight_covers,uld_pieces,house_pieces,house_weight) SELECT tenant_id,movement_id,entry_no,1,'X-1','PMC12345MU',110,10,500,380,380,
        true,6,1,0 FROM cargo_air.house_waybill WHERE tenant_id=$1 AND movement_id='AM-1' AND shipment_id='SH-8' AND ended_at IS NULL`}
	end8 := `UPDATE cargo_air.house_waybill SET end_kind='DETACHED',ended_by='raw-1',ended_at=associated_at,end_entered_at=now()
        WHERE tenant_id=$1 AND movement_id='AM-1' AND shipment_id='SH-8' AND ended_at IS NULL`
	errRollback := errors.New("rolled back")
	run := func(statements []string, rollback bool) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range statements {
				var args []any
				if strings.Contains(s, "$1") {
					args = append(args, f.tenant)
				}
				if _, err := e.Exec(ctx, s, args...); err != nil {
					return err
				}
			}
			if rollback {
				return errRollback
			}
			return nil
		})
	}
	if err := run(append(append([]string{}, sh8...), end8), false); !errors.As(err, &pgErr) ||
		pgErr.Code+" "+pgErr.ConstraintName != "23514 house_waybill_uld_with_entry" {
		t.Fatalf("a house's ULD row with its entry ended in the same transaction, past AIR: %v", err)
	}
	if err := run(append(append([]string{}, sh8...), "SET CONSTRAINTS cargo_air.house_waybill_uld_with_entry IMMEDIATE"), true); !errors.Is(err, errRollback) {
		t.Fatalf("the same ULD row with its entry live: %v", err)
	}
	unlink := func(command string, revision int64, booking string) (api.Receipt, error) {
		return f.module.UnlinkCarrierBooking(ctx, api.UnlinkCarrierBooking{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", MovementID: "AM-1",
			ExpectedRevision: revision, BookingID: booking, Reason: "space released", OccurredAt: f.at.Add(2 * time.Hour)})
	}
	if _, err := unlink("unlink-early", m.Revision, "BK-2"); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("BK-2 taken off with SH-2 on it: %v", err)
	}
	for name, booking := range map[string]string{"with SH-2 on it": "BK-2", "the MAWB's booking": "BK-1"} {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			_, err := e.Exec(ctx, `INSERT INTO cargo_air.booking_unlink (tenant_id,movement_id,unlink_no,booking_id,link_no,reason,unlinked_by,unlinked_at,
                entered_at) SELECT $1,'AM-1',1,booking_id,max(link_no),'raw','ops-1',now(),now() FROM cargo_air.booking_link
                WHERE tenant_id=$1 AND movement_id='AM-1' AND booking_id=$2 GROUP BY booking_id`, f.tenant, booking)
			return err
		})
		if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != "23514 booking_unlink_rules" {
			t.Fatalf("%s taken off past AIR: %v", name, err)
		}
	}
	f.w.mu.Lock()
	p.ConsolidationID = ""
	f.w.plans["SH-2"] = p
	f.w.mu.Unlock()
	if _, err := f.module.EndHouseWaybillAssociation(ctx, api.EndHouseWaybillAssociation{CommandID: "end-SH-2", TenantID: f.tenant, ActorID: "ops-1",
		MovementID: "AM-1", ExpectedRevision: m.Revision, ShipmentID: "SH-2", OccurredAt: f.at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := unlink("unlink-BK-2", m.Revision+1, "BK-2"); err != nil {
		t.Fatal(err)
	}
	if m = f.get(t, "AM-1"); len(m.Bookings) != 1 || m.Bookings[0] != "BK-1" {
		t.Fatalf("BK-2 taken off: %+v", m.Bookings)
	}
}
