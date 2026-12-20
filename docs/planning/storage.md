# Storage

This document records decisions agreed so far for step 2, storage (issue #3). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

The owner said several storage statements in [docs/design.md](../design.md) are less firmly decided than that document makes them sound. This planning note is the place those points are being reconsidered.

## Agreed decisions

### Scope of this step

Step 2 is planning storage: the SQLite Go interface, and the tables for open items that stay until resolved (currently called active incidents in the design), topic configuration, and the input and output logs.

Full table schemas are not defined in this step. Tables are named, only the obvious columns are recorded, and the full schema is left as work in progress until the related behavior is designed.

### Store

- SQLite is the store, behind a Go interface so the design stays database-agnostic.
- Use a pure Go SQLite driver. The owner sees no reason to ship a C driver, which also keeps container images pure Go.

### Configuration stored in full

- Each topic and subtopic stores its own full configuration definition.
- Each escalation level of each severity curve stores its own full definition, including targets and notification frequency.
- Inheritance and overrides are convenience features for other projects that edit configuration for people. Klaxoff reads the full definitions.

### Other data stored in SQLite

Also stored in SQLite:

- routing rules
- recipient and channel targets
- mute schedules
- escalation policies
- ack limits
- topic configuration
- log retention
- effluent channel configuration

Effluent channel configuration belongs in SQLite so it can be changed while Klaxoff is running.

Effluent channels may also be configured through Docker Compose environment variables, a config file that is not the core config file, and possibly runtime flags. How those sources combine is not decided now. Effluent channel configuration will be discussed when that work is reached. The later places are the planning issues for the slog effluent channel (#15) and dockerization (#23).

### Schema changes

- Schema changes use schema versions with a migration facility.
- The database is migrated on launch.

### Tables in scope

#### Open items that stay until resolved

Currently called active incidents in the design.

Obvious from the existing design:

- The table holds one open item per source and subject.
- Resolving removes it.

The rest of the schema is work in progress.

#### Topic configuration

Obvious from the existing design:

- Each topic and subtopic stores its own full configuration.

The rest of the schema is work in progress.

#### Input and output logs

Obvious from the existing design:

- The logs record inputs and delivery records.
- They are pruned by retention settings.

The rest of the schema is work in progress.

## Open questions

These items are still undecided.

- Plugin-specific settings: JSON blobs, or plugin-specific tables. The design currently says JSON blobs that the plugin validates, but the owner considers that less firm than the design doc makes it sound.
- Names for message kinds. One kind is a one-time notification that is sent, retried if delivery fails, and then dropped, with no stored state for persistence, escalation, or user action. The other kind stays until the source or a user resolves it. "Incident" is a candidate for the second kind, but the owner notes that a resolution-required reminder such as "pick up beer for the party" does not feel like an incident. Names are not chosen yet.
- The storage Go interface, to be discussed per table: which operations each table exposes.
- Full schemas for the tables, left as work in progress.
- How effluent channel configuration from SQLite, Compose environment variables, a non-core config file, and runtime flags would combine. Deferred to the later effluent discussion.
