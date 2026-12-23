# Personal data requests (V2.172)

Scope: `验收标准_阶段10_收尾余项.md` 二. A person asks the tenant to read, correct or delete what it keeps of them (PIPL articles 44 to 47). The tenant's privacy staff handle the request in Cargo; the person never calls Cargo.

**Permissions** (the `privacy` role holds them all):
- `org:HandlePersonalDataRequests` (by name) for the requests.
- Each context's own search permission, by name: `org:FindPersonalData`, `com:FindPersonalData`, `sea:FindPersonalData`, `doc:FindPersonalData`.
- The reads of the copy: `org:ReadPartyContacts`, `com:ReadOrderContacts`, `com:ReadRestrictedOrderContacts`, `sea:ReadVgmSignatory`.

**Open** — `POST /v1/personal-data-requests` with `kind` (`ACCESS`, `CORRECTION`, `DELETION`), `requester_reference` (a ticket, not the person's details), any of `name`, `phone`, `email`, and `occurred_at`:
- Cargo looks for the values in every version of ORG's contacts, COM's order contacts (restricted ones too), SEA's VGM signatories, and then DOC's dispatches that name the contacts found.
- Names are compared in lower case with blanks collapsed, phones by their digits (five or more), e-mails in lower case.
- The request keeps where the person was found (`hits`) and which fields were given (`looked_for`), never the values.
- SEA logs each signature found as a read for the person's own request.

**Copy** — `POST /v1/personal-data-requests/{request_id}/copy`:
- Cargo reads the values at each hit through the contexts' own reads, with the purpose `DATA_SUBJECT_REQUEST`; each context logs its reads.
- It answers the copy, notes it on the request, and the request becomes `ANSWERED`.
- A dispatch has no values: its hit says which contacts it named.

**Correct or delete**:
- Use the contexts' commands: ORG's `POST /v1/parties/{party_id}/contacts/{contact_id}/change` and `…/erase`, COM's `POST /v1/orders/{order_id}/erase-contacts`.
- Then note what was done: `POST …/notes`, with no personal data in the note.

**Close** — `POST …/close` with the `outcome`.

**Read** — `GET /v1/personal-data-requests` and `GET /v1/personal-data-requests/{request_id}`.

**Retention**: a request is kept three years after it is closed, then purged by the worker.

**To-dos** (role `privacy`, module `PLATFORM` and `ORG`):
- requests open or answered for ten days or more;
- parties archived 36 months ago whose contacts ORG still keeps (erase them; ORG never erases on its own).
