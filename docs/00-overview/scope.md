# Project Scope
## 1. Purpose

This document defines the boundaries of the initial Rocket Tracker project.

It identifies the functionality included in the initial prototype, features deliberately excluded, system responsibilities, constraints and assumptions.

The objective is to maintain a manageable development scope while allowing reasonable future extensions.

## 2. Project Scope
### 2.1 In Scope

The initial version of Rocket Tracker will include the following capabilities.

**Backend**
- A Go backend responsible for managing launch information.
- Integration with one external launch-schedule provider.
- Retrieval and processing of upcoming launch schedules and information.
- Storage of launch information and basic historical records.
- HTTP API for providing launch information to connected devices.
- HTTP API for rocket configurations, timed launch events, and periodic device heartbeats.
- Realtime communication for distributing launch status updates and simulated telemetry and trajectory data, clearly labeled as simulated.
- Management of device connections and communication status.

**Embedded Device**
- One ESP32 device as the initial hardware target.
- A 0.96-inch OLED display for presenting launch information.
- Retrieval of upcoming launch information through HTTP.
- Retrieval of rocket configuration and its countdown and timed launch-event sequence through HTTP.
- Display of scheduled launch countdowns.
- MQTT connection beginning at the first launch event for realtime updates, including HOLD, GO and ABORT; disconnect after the final launch event and request the next launch.
- Periodic HTTP heartbeat throughout the cycle, including while MQTT is intentionally disconnected.
- Display of simulated telemetry and trajectory information during launch, clearly labeled as simulated.
- Automatic recovery from temporary communication interruptions.

The backend should be designed without unnecessary single-device assumptions, allowing additional devices to be introduced in the future.

**Monitoring Dashboard**

A simple web dashboard will be included for operational monitoring.

Its initial responsibilities will include:

- Backend service health.
- External provider synchronization status.
- Connected device status.
- Recent system errors and relevant operational information.

The dashboard is intended for system administration and monitoring, not as a complete alternative to the embedded device interface.

**Data Persistence**

The system will maintain:

- Upcoming launch information.
- Basic historical launch records.
- Relevant launch status information.
- Operational information required for monitoring and troubleshooting.

Detailed historical telemetry storage and analytics are not required initially.

**Deployment**
The system will support local deployment or deployment on privately managed server infrastructure.
Backend services and required infrastructure will be self-hosted.
An external launch-schedule provider will remain a dependency. Telemetry and trajectory data will be simulated for the prototype and will not require an external provider.
### 2.2 Out of Scope

The following capabilities are explicitly excluded from the initial prototype:

- Native Android and iOS applications.
- A public-facing launch monitoring website.
- User registration, authentication and account management for end users.
- Payments, subscriptions or commercial functionality.
- Social features and community interactions.
- Direct communication with or control of rockets.
- Direct telemetry collection from rockets or ground stations.
- Development of custom telemetry acquisition hardware.
- Advanced historical launch analytics.
- Detailed historical telemetry storage and visualization.
- Support for multiple embedded hardware platforms.
- Commercial-scale infrastructure and production-grade high-availability deployment.

These features may be reconsidered in future project iterations if they become relevant.

## 3. System Boundaries

Rocket Tracker is responsible for collecting, processing, storing and distributing launch schedule information to connected devices, and for providing clearly labeled simulated telemetry and trajectory data in the prototype.

Launch schedules come from an external provider. Prototype telemetry and trajectory data are simulated rather than supplied by an external telemetry provider; Rocket Tracker does not collect data directly from rockets or ground stations.

### 3.1 Internal Responsibilities

The project is responsible for:

- Launch information ingestion and processing.
- Generation and clear labeling of simulated telemetry and trajectory data for the prototype.
- Launch data persistence and retrieval.
- Backend API functionality.
- Realtime event distribution.
- Device communication and synchronization.
- ESP32 firmware.
- OLED information presentation.
- Operational monitoring.
- Handling communication failures and unavailable external information.

### 3.2 External Dependencies

The system depends on:

- An external launch-schedule provider.
- Network and internet connectivity.
- Time synchronization services.
- Required messaging infrastructure, including an MQTT broker if used.

The availability, accuracy and update frequency of externally supplied launch-schedule information are not controlled by Rocket Tracker. Telemetry and trajectory data in the prototype are simulated and do not depend on an external provider.

## 4. Constraints

The initial project is subject to the following constraints:

**Hardware**
The initial embedded platform is an ESP32.
The display is a 0.96-inch OLED.
Display resolution, memory and processing capabilities impose limitations on the amount and complexity of information presented.
**Connectivity**
The ESP32 requires network connectivity to retrieve and synchronize information.
Realtime communication depends on the availability of the backend and messaging infrastructure.
Temporary connectivity interruptions must be handled without causing incorrect information to be presented as current.
**External Data**
Launch schedule information depends on the selected external provider.
Telemetry and trajectory data are simulated for the prototype, clearly labeled as simulated, and do not depend on an external data source.
The launch-schedule provider may introduce limitations such as API rate limits, authentication requirements, data delays or service interruptions.
**Infrastructure**
The initial deployment will use locally managed or privately hosted infrastructure.

The system should avoid unnecessary dependencies on managed cloud services.
## 5. Assumptions

The following assumptions guide the initial project design:

- One external launch-schedule provider will be selected; its availability, access requirements and suitability remain to be validated.
- Simulated telemetry and trajectory data can be used and clearly labeled in the prototype without an external telemetry provider.
- The ESP32 can establish network connectivity to the backend and realtime messaging infrastructure.
- The initial deployment can run the backend and required infrastructure within a self-managed environment.
- External launch-schedule information may not always be available or updated in real time.
- The initial system will operate with one physical ESP32 device, while keeping future multi-device support possible.

These assumptions should be validated during the requirements and design phases.

## 6. Future Considerations

The following features are potential extensions but are not required for the initial prototype:

- Support for multiple launch information providers.
- Support for multiple ESP32 devices and device management.
- Additional embedded hardware and display platforms.
- A more complete web dashboard for launch visualization.
- Public API access for external integrations.
- User accounts and device registration.
- Detailed launch history and telemetry storage.
- Historical telemetry visualization and analytics.
- Notifications through additional channels.
- More advanced monitoring and observability.

Future additions should be evaluated independently rather than automatically becoming part of the initial scope.

## 7. Definition of Project Completion

The initial project will be considered complete when the following conditions are met:

- The backend successfully retrieves upcoming launch information from at least one external provider.
- Launch information is processed and stored.
- The backend exposes the required launch information through an HTTP API.
- The device retrieves rocket configuration and timed events, and sends periodic HTTP heartbeats.
- An ESP32 successfully retrieves and displays upcoming launch information.
- The device displays a countdown based on the scheduled launch time.
- Realtime launch status updates can be distributed to and displayed by the device.
- MQTT is used during the event sequence, then the device returns to the next-launch countdown cycle after the final event.
- Simulated telemetry and trajectory information can be processed and displayed with clear labeling that it is simulated.
- The device handles temporary network and messaging interruptions and can recover its connection.
- Basic historical launch information is maintained.
- A simple monitoring dashboard provides visibility into backend health, provider synchronization and device connectivity.
- The system can be deployed in a locally managed or privately hosted environment.

The initial release prioritizes a functional and reliable end-to-end prototype over feature completeness, large-scale deployment or commercial readiness.