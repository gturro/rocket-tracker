# Project Vision
## 1. Overview

Rocket Tracker is a rocket launch monitoring system designed to collect, process and distribute information about upcoming and ongoing rocket launches.

The system combines a backend service responsible for gathering and managing launch information with embedded devices that display relevant launch data through small OLED screens.

The primary objective is to create a functional prototype capable of providing launch schedules, countdowns and launch status updates, together with clearly labeled simulated telemetry and trajectory information.

## 2. Problem Statement

Rocket launch information is distributed across different sources and platforms. Monitoring upcoming launches and following their progress often requires accessing multiple websites or applications.

This project aims to centralize relevant launch information and make it accessible through a dedicated, compact physical device.

The system should provide an accessible way to monitor upcoming launches and follow launch events without requiring continuous interaction with a computer or mobile application.

## 3. Vision Statement

Build a compact and accessible rocket launch monitoring system that transforms distributed launch information into an accessible experience through connected embedded devices.

The project should provide a practical combination of launch scheduling, countdowns, status notifications and clearly identified simulated flight telemetry and trajectory data while serving as an opportunity to explore backend engineering, embedded development and system design.

## 4. Target Users

The primary user is myself, who will use the system for personal rocket launch monitoring and as a learning platform.

The system may eventually support additional users with their own devices, although multi-user functionality is not a primary objective of the initial prototype.

## 5. Key Capabilities

The system is intended to provide the following capabilities:

- Collect and centralize upcoming rocket launch information.
- Retrieve launch schedules and relevant launch details.
- Display upcoming launch information on connected embedded devices.
- Provide countdown information until the scheduled launch.
- Distribute launch status updates, including HOLD and ABORT events.
- Display clearly labeled simulated telemetry and trajectory information during launch.
- Keep connected devices synchronized with the latest available launch information.
- Retrieve rocket configurations and timed launch events, use MQTT during the launch event sequence, and report device health through periodic HTTP heartbeats.

## 6. Success Criteria

The initial project will be considered successful when:

- The backend can retrieve and maintain information about upcoming launches.
- An ESP32 device can communicate with the backend and retrieve launch information.
- The OLED display can present relevant launch details and countdown information.
- The device can receive and display real-time launch status changes.
- The system can provide clearly labeled simulated telemetry and trajectory information during a launch.
- The system behaves predictably when communication is interrupted or information becomes unavailable.

## 7. Project Principles

The following principles will guide development:

Simplicity: Prioritize a functional and understandable prototype over unnecessary complexity.
Reliability: Handle communication interruptions and unexpected system states gracefully.
Modularity: Keep backend responsibilities and embedded device responsibilities clearly separated.
Extensibility: Avoid unnecessary restrictions that would prevent future support for additional devices or launch information providers.
Learning: Favor designs that encourage understanding of system architecture, communication protocols and software engineering practices.