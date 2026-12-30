# yafe

YaFE (**Y**et **a**nother **F**low **E**ngine) - a lightweight **Go-based workflow engine** that executes steps defined
in simple YAML files. Ideal for small CI/CD, deployment scripts, and other automation tasks.

It's a single binary and features a full web interface.

Already familiar with _yafe_? **[Deploy it now](./Deployment.md)** or see **[Configuration](./Configuration.md)**.

## Key Features

- **Flows in YAML**: steps with outputs, secrets and tools they need, checked strictly so a typo doesn't go unnoticed.
  See the [flow reference](./Flows.md).
- **Run directly or as a daemon**: `yafe run` runs a flow once, `yafe serve` queues jobs, runs them on
  [schedules](./Usage.md#daemon-mode) and serves the web interface.
- **CLI, REST API and MCP**: manage flows, jobs and schedules from the command line, the [REST API](./Usage.md#rest-api)
  or AI agents through the [Model Context Protocol](./Usage.md#mcp).
- **Access control**: API keys with roles and single sign-on with OpenID Connect, see
  [Authentication](./Configuration.md#authentication).
- **Secret store**: secrets added at runtime and granted to single flows, see [Secret Store](./Usage.md#secret-store).
- **Step sandbox**: restricts the files steps can access, see [Step Sandbox](./Configuration.md#step-sandbox).
- **Ready-made flows**: report OS packages, container images and releases to
  [upda](https://git.myservermanager.com/varakh/upda), see [contrib/flows](./contrib/flows).
- **Monitoring**: It provides a Prometheus endpoint and traces over OTLP, so that _yafe_ itself can
  be [monitored](./Monitoring.md).

Please head over to the [Usage](./Usage.md) section to dive into using _yafe_. Before, make sure that you have
_yafe_ [deployed](./Deployment.md).
