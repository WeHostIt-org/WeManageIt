### Features

#### Plugins

- A plugin of a whole product can have a workspace of its own in the switcher, with its tabs in the sidebar (plugin API 25)
- A plugin can show pages of its service inside WeManageIt, in a closed frame where people sign in as themselves (plugin API 25)
- A plugin can say when Servers are to be left alone, such as during a live event, and changes to the Servers an administrator chose then wait (plugin API 26)
- A service can show its own people how those Servers are doing: load, open alerts and the last backup (plugin API 27)
- A plugin can show what a connected service knows about a person on that person's page in Identity & Access, such as their roles there (plugin API 28)

#### Audit

- Audit entries forwarded as JSON, and the JSON lines export, name their format and product, so WeManageIt and WeStreamIt can be searched together

### Fixes and improvements

#### Notifications

- A plugin's Channel gets each alert's key also without a route, so two alerts with the same title are no longer taken for one
