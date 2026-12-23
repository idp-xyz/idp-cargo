// The commands the contract does not describe (the hand-written routes of RATE, SEA and FIN, and the evidence upload:
// Op.Legacy, their bodies described in their adapters): whether each takes occurred_at and If-Match, read from its
// handler (十之三 N1). A test re-reads the handlers (occurred_at in the body; ExpectedRevision or ExpectedVersion in the
// command) and fails when this table and the Go source part, or when the contract gains an undescribed command.

export interface LegacyCommand {
  method: 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  path: string;
  occurredAt: boolean;
  ifMatch: boolean;
  /** not a JSON command (a file upload): prepareCommand refuses it */
  upload?: boolean;
}

export const legacyCommands: readonly LegacyCommand[] = [
  { method: 'POST', path: '/v1/charge-codes', occurredAt: true, ifMatch: false }, // defineChargeCode
  { method: 'POST', path: '/v1/charge-codes/{code}/deactivate', occurredAt: true, ifMatch: true }, // deactivateChargeCode
  { method: 'POST', path: '/v1/charge-codes/{code}/reactivate', occurredAt: true, ifMatch: true }, // reactivateChargeCode
  { method: 'POST', path: '/v1/charge-codes/{code}/revise', occurredAt: true, ifMatch: true }, // reviseChargeCode
  { method: 'POST', path: '/v1/container-visits', occurredAt: true, ifMatch: false }, // assignContainer
  { method: 'POST', path: '/v1/container-visits/{visit}/events', occurredAt: true, ifMatch: true }, // recordContainerEvent
  { method: 'POST', path: '/v1/container-visits/{visit}/release', occurredAt: true, ifMatch: true }, // releaseContainer
  { method: 'POST', path: '/v1/container-visits/{visit}/seals', occurredAt: true, ifMatch: true }, // recordSeal
  { method: 'POST', path: '/v1/container-visits/{visit}/stuffing-done', occurredAt: true, ifMatch: true }, // recordStuffingDone
  { method: 'POST', path: '/v1/container-visits/{visit}/vgm-assertions', occurredAt: true, ifMatch: true }, // assertVgm
  { method: 'POST', path: '/v1/container-visits/{visit}/vgm-assertions/{version}/signatory-reads', occurredAt: false, ifMatch: false }, // readSignatory
  { method: 'POST', path: '/v1/container-visits/{visit}/vgm-response', occurredAt: true, ifMatch: true }, // recordVgmResponse
  { method: 'POST', path: '/v1/evidence-files', occurredAt: false, ifMatch: false, upload: true }, // upload
  { method: 'POST', path: '/v1/fin/cost-review-requests', occurredAt: false, ifMatch: false }, // requestCostReview
  { method: 'POST', path: '/v1/fin/cost-review-requests/{requestId}/resolution', occurredAt: false, ifMatch: false }, // resolveCostReview
  { method: 'POST', path: '/v1/hbl-series', occurredAt: true, ifMatch: false }, // registerHblSeries
  { method: 'POST', path: '/v1/ocean-movements', occurredAt: true, ifMatch: false }, // openMovement
  { method: 'POST', path: '/v1/ocean-movements/{movement}/cancel', occurredAt: true, ifMatch: true }, // cancelMovement
  { method: 'POST', path: '/v1/ocean-movements/{movement}/carrier-facts', occurredAt: true, ifMatch: true }, // recordCarrierFact
  { method: 'POST', path: '/v1/ocean-movements/{movement}/finalize-doc-facts', occurredAt: true, ifMatch: true }, // finalizeDocFacts
  { method: 'POST', path: '/v1/ocean-movements/{movement}/house-bills', occurredAt: true, ifMatch: true }, // associateHouseBill
  { method: 'POST', path: '/v1/ocean-movements/{movement}/house-bills/{shipment}/end', occurredAt: true, ifMatch: true }, // endHouseBill
  { method: 'POST', path: '/v1/ocean-movements/{movement}/house-bills/{shipment}/refresh', occurredAt: true, ifMatch: true }, // refreshHouseBill
  { method: 'POST', path: '/v1/ocean-movements/{movement}/link-carrier-booking', occurredAt: true, ifMatch: true }, // linkCarrierBooking
  { method: 'POST', path: '/v1/ocean-movements/{movement}/master-bills', occurredAt: true, ifMatch: true }, // recordMasterBill
  { method: 'POST', path: '/v1/quotes', occurredAt: true, ifMatch: false }, // createQuote
  { method: 'POST', path: '/v1/quotes/{quote}/accept', occurredAt: true, ifMatch: true }, // accept
  { method: 'POST', path: '/v1/quotes/{quote}/approve-price', occurredAt: true, ifMatch: true }, // approvePrice
  { method: 'POST', path: '/v1/quotes/{quote}/expire', occurredAt: true, ifMatch: true }, // expire
  { method: 'POST', path: '/v1/rate-cards', occurredAt: true, ifMatch: false }, // createRateCard
  { method: 'POST', path: '/v1/rate-cards/{card}/versions', occurredAt: true, ifMatch: true }, // draftVersion
  { method: 'PUT', path: '/v1/rate-cards/{card}/versions/{version}/entries', occurredAt: true, ifMatch: true }, // setEntries
  { method: 'POST', path: '/v1/rate-cards/{card}/versions/{version}/publish', occurredAt: true, ifMatch: true }, // publishVersion
  { method: 'POST', path: '/v1/rate-cards/{card}/versions/{version}/withdraw', occurredAt: true, ifMatch: true }, // withdrawVersion
  { method: 'POST', path: '/v1/rate-evaluations', occurredAt: true, ifMatch: false }, // evaluateRates
];
