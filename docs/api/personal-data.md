# Personal data requests (V2.172)

Scope: `验收标准_阶段10_收尾余项.md` 二. A person asks the tenant to read, correct or delete what it keeps of them (PIPL articles 44 to 47). The tenant's privacy staff handle the request in Cargo; the person never calls Cargo.

**Permissions** (the `privacy` role holds them all):
- `org:HandlePersonalDataRequests` (by name) for the requests.
- Each context's own search permission, by name: `org:FindPersonalData`, `com:FindPersonalData`, `sea:FindPersonalData`, `doc:FindPersonalData`.
- The copy's reads: ORG's and COM's under their `FindPersonalData`, SEA's under `sea:ReadVgmSignatory`.

**Open** — `POST /v1/personal-data-requests` with `kind` (`ACCESS`, `CORRECTION`, `DELETION`), `requester_reference` (a ticket, not the person's details), any of `name`, `phone`, `email`, and `occurred_at`:
- Cargo looks for the values in every version of ORG's contacts, COM's order contacts (restricted ones too), SEA's VGM signatories, and then DOC's dispatches that name the contacts found.
- Since V2.199 also for the name among the people who signed in to Cargo (context `PLATFORM`, kind `PERSON`, the subject is the person's id).
- Every value is first folded: full-width letters, digits and signs become ASCII; the ideographic and no-break spaces become spaces.
- Names are compared in lower case with blanks collapsed, and e-mails in lower case.
- Phones are compared by their digits before any extension (转, 分机, ext, x, #), without leading zeros, seven digits or more.
  - Two phones match when they are equal, or when the shorter one ends the longer one and the longer has at most three digits more (a country code).
  - So `+86 138…`, `0086 138…` and `138…` match, and so do `040 …` and `+49 40 …`.
- A hit names its place without personal data: an ORG contact by its key (a hash), an order contact by its role, and the versions that hold the values.
- The request lists `to_check`, the hits that matched on a name alone or on a phone alone (a common name; a landline that ends a mobile): check that they are the person before the copy.
- A hit holds every version of its contact or role that matched; when they are different people, copy the hit and say so in a note (the versions are not chosen one by one).
- Each context lists at most 1000 places. The request's `incomplete` names those that had more; narrow the search and open another request.
- The request keeps where the person was found (`hits`) and which fields were given (`looked_for`), never the values.
- SEA logs each signature found as a read for the person's own request.

**Copy** — `POST /v1/personal-data-requests/{request_id}/copy` with `hits`, the numbers of the hits confirmed as the person (at least one):
- Cargo reads exactly the versions each confirmed hit found, through the contexts' own reads for the person's own request (purpose `DATA_SUBJECT_REQUEST`). Each context logs that read alone.
- A contact changed since to another person is not in the copy: the copy reads the version found, not the current one.
- A dispatch has no values: its hit says which contacts it named.
- A person who signed in: the name and the roles kept now.
- The copy is noted on the request (`a copy of hits …`), and the request becomes `ANSWERED`.

**Correct or delete**:
- Use the contexts' commands (an archived party's contacts can still be erased; nothing else changes in its address book): ORG's `POST /v1/parties/{party_id}/contacts/{contact_id}/change` and `…/erase`, COM's `POST /v1/orders/{order_id}/erase-contacts`.
- Then note what was done: `POST …/notes`, with no personal data in the note.
- The name of a person who signed in is the identity platform's: correct it there; Cargo takes it at the next sign-in, and deletes it three years after the last one.

**Close** — `POST …/close` with the `outcome`.

**Read** — `GET /v1/personal-data-requests` and `GET /v1/personal-data-requests/{request_id}`.

**Retention**: a request is kept three years after it is closed, a person who signed in three years after the last sign-in; then the worker purges them.

**To-dos** (role `privacy`, module `PLATFORM` and `ORG`):
- requests open or answered for ten days or more;
- parties archived 36 months ago whose contacts ORG still keeps (erase them; ORG never erases on its own).
