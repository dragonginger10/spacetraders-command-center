# 06 Modules on the ship page

Read `00-rules.md` first. Needs task 05.

In the Shipwright panel (`ship_panels.go`, `templates/ship.html`), add a Modules list beside Mounts, built the same way:
- every installed module by name, with a Remove button when at a shipyard
- an Install select of `MODULE_` goods in the cargo, when at a shipyard
- "No modules." when empty

Removing asks for confirmation the same way other destructive actions do (see `confirmFor`).

Check: web tests at a shipyard, away from one, and with no modules.
