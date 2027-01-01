<p align="center">
  <img src="https://raw.githubusercontent.com/Pi-in-Go/pig-atelier/main/assets/card.webp" alt="pig-atelier — PiG Piglet" width="100%">
</p>

# `pig-atelier-batteries`

Batteries-included fused derivative of [`pig-atelier`](../pig-atelier/README.md) composed via `extends: local:../pig-atelier/piglet.yaml`.

`pig-atelier` stays pure (just `pi-atelier` + the D91 Atelier frontend, matching upstream). `pig-atelier-batteries` inherits all of `pig-atelier` with zero duplicated code and fuses the three companion Go extensions from [`Pi-in-Go/pigpen`](https://github.com/Pi-in-Go/pigpen) so every Atelier sidebar panel and notification hook works out of the box in one single binary:

- **`rpiv-todo`** (`todo` tool + `/todos`) → drives Atelier's **Todos** sidebar panel.
- **`rpiv-ask-user-question`** (`ask_user_question` tool) → emits `rpiv:ask-user:blocked` to trigger Atelier's **input-requested** completion notifications.
- **`pi-subagents`** (`subagent`, `subagent_agents`, `subagent_reply`, `subagent_resume`, `subagent_status`, `subagent_steer`, `subagent_stop`, `subagent_wait`) → drives Atelier's **Subagents** sidebar panel and `/atelier usage` cost-curve graph.
