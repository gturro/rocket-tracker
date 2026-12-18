# User Stories

These stories describe observable outcomes for the initial prototype. They
complement the functional requirements without prescribing implementation.

## Device user

### US-001 — View the next launch

**As a device user, I want to see the next scheduled launch and its relevant
details so that I can monitor an upcoming launch without using a computer.**

**Acceptance conditions**

- The device can obtain the next available launch.
- The display identifies the launch and shows its scheduled time.
- When no upcoming launch is available, the display communicates that state
  rather than showing an old launch as current.

### US-002 — Follow the countdown

**As a device user, I want to see the countdown to the scheduled launch so
that I can follow its progress.**

**Acceptance conditions**

- The device derives the countdown from the scheduled launch time.
- The countdown updates while the device is connected.
- The display distinguishes a countdown from a launch status or event.

### US-003 — See launch status events

**As a device user, I want to see launch status changes so that I know when a
launch is on hold, cleared to proceed, or aborted.**

**Acceptance conditions**

- The device can display the supported `HOLD`, `GO`, and `ABORT` events.
- A received status is distinguishable from the scheduled countdown.
- The device does not present an unavailable status as a confirmed event.

### US-004 — Recognize simulated flight information

**As a device user, I want flight information to be clearly identified as
simulated so that I do not mistake prototype data for actual rocket
telemetry.**

**Acceptance conditions**

- Any prototype telemetry shown on the device is explicitly labeled
  simulated.
- Any prototype trajectory shown on the device is explicitly labeled
  simulated.
- The device does not imply that simulated telemetry or trajectory came from a
  rocket, ground station, or live telemetry provider.

### US-005 — Recover after communication loss

**As a device user, I want the device to communicate its unavailable or stale
state and recover when connectivity returns so that displayed information is
not misleading.**

**Acceptance conditions**

- The device indicates when required launch information or communication is
  unavailable or stale.
- The device does not continue to present unavailable information as current.
- After connectivity returns, the device can resynchronize and display the
  latest available launch information and status.

## Operator

### US-006 — Monitor system health

**As an operator, I want a dashboard showing backend health so that I can
recognize when the system needs attention.**

**Acceptance conditions**

- The dashboard presents the current backend health state.
- An unhealthy or unavailable backend state is distinguishable from a healthy
  state.

### US-007 — Monitor provider synchronization

**As an operator, I want to see external provider synchronization status so
that I know whether launch information is being refreshed.**

**Acceptance conditions**

- The dashboard shows whether provider synchronization is active,
  unavailable, or has encountered an error.
- The dashboard identifies when the displayed provider information is not
  current.

### US-008 — Monitor connected devices

**As an operator, I want to see device connection status so that I can
identify communication problems affecting the prototype.**

**Acceptance conditions**

- The dashboard lists the device connection state.
- A disconnected or unavailable device is distinguishable from a connected
  device.
- The dashboard does not claim that a device is connected when its status is
  unknown.

### US-009 — Review operational problems

**As an operator, I want to review recent system errors and relevant
operational information so that I can investigate failures and recovery.**

**Acceptance conditions**

- The dashboard presents recent errors or operational warnings when they are
  available.
- The information identifies the affected system area when that information
  is available.
- The dashboard makes clear when no recent information is available.

### US-010 — Confirm recovery

**As an operator, I want to see when services, provider synchronization, and
devices recover so that I can verify that an interruption has been resolved.**

**Acceptance conditions**

- A recovered component is distinguishable from one that remains unavailable.
- The dashboard reflects the latest known state after recovery.
- Recovery information does not imply that missing historical data was
  reconstructed.

### US-011 — Follow the launch event cycle

**As a device user, I want the device to retrieve rocket configuration and
timed launch events, connect to live updates when the first event begins, and
move to the next launch after the final event.**

**Acceptance conditions**

- The device obtains rocket type, countdown information, and the ordered timed
  event sequence and displays the upcoming countdown without keeping MQTT open.
- At the first event it connects to MQTT; after the final event it disconnects,
  requests the next upcoming launch, and starts the cycle again.

### US-012 — Monitor a device independently of MQTT

**As an operator, I want periodic HTTP heartbeats so that I can monitor device
availability even when it is intentionally disconnected from MQTT.**

**Acceptance conditions**

- The device sends heartbeats during both the countdown and event phases.
- The dashboard distinguishes recent heartbeat availability from MQTT
  connectivity and does not label intentional MQTT disconnection as device failure.
