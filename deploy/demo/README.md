# A bundle to try the import wizard with

`make demo` writes `iglu-demo-config.zip` here each time it starts. It is the demo's own
configuration (policies, groups, roles, egress sets, registries, profiles and naming
rules) plus one group, **Data Science**, and one policy, **Data-Science-Sandbox**, that
the demo does not have. It is signed with the demo's key, so it imports without a warning.

To try it, sign in as Carol Clark, open **Admin → Settings → Configuration export &
import**, choose the file and follow the wizard. The file is not committed.
