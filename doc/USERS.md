# Users and workspaces

KubeNDT has accounts. Each one has a role on the platform and a level in every namespace it can reach, and a namespace belongs to whoever created it. This page says what each of those may do, where it is kept, and where the isolation ends.

## Accounts and roles

| Role | What it is |
|---|---|
| `owner` | The account `admin`, created at the first start on a cluster with `KUBENDT_ADMIN_PASSWORD`, which is ignored after that. It names and demotes admins, saves the platform's settings, switches the cluster and deletes the orphans the state browser marks, and cannot be disabled, deleted or demoted. |
| `admin` | Has the owner level in every namespace, sees the cluster, its kubeconfig and the backend's log and manages the plain users. It never changes the owner or another admin. |
| `user` | Sees only the namespaces it owns or was invited to. It creates namespaces only when its account says so. |

An admin creates accounts from the **Accounts** page or with `POST /users`. A password left empty is generated and shown once. Either way the account must set its own at the first sign-in, and nothing else answers until it does.

A login without a username is the owner's, so scripts written before accounts keep working.

## Levels in a namespace

The owner of a namespace invites other accounts and gives each a level. An admin can do the same from an account's card.

| Level | May |
|---|---|
| `viewer` | See the lab: topology, pods, links, files, history. Not its secrets: the keys and passwords of an action come masked, a file marked sensitive is not served. |
| `operator` | Also work on the pods without changing the lab: shells, captures, traces, throughput tests. |
| `editor` | Also change the lab: deploy, modify, configure, restart, files, layout, icons, history. |
| owner | Also delete the namespace, clear it, share it and hand it over, turn configuring off in it, and open its state browser. |

An operator has a shell, so it can change a node by hand. What it cannot do is change the lab through KubeNDT, so nothing it types is kept or replayed.

Sharing is `PUT /namespaces/access/{namespace}` with the owner and the guests, or the **Options** dialog, from a namespace's row on the Home and from the namespace menu. A namespace can be made with its guests already, under **Options** in **New namespace** or as `guests` in `POST /namespaces/`. Handing a namespace over names a new owner, and the old one stays as an editor. A deleted account leaves every guest list, and its namespaces pass to the account the delete names, or to the admins.

## Quotas

An account carries three limits, each `0` for none: the namespaces it may own, the pods across them, and the pods in any one of them. An account without figures of its own takes the defaults of the environment (`KUBENDT_QUOTA_NAMESPACES`, `KUBENDT_QUOTA_PODS`, `KUBENDT_QUOTA_PODS_PER_NAMESPACE`). Admins are never counted.

A lab counts against its owner, whoever deploys into it. The check runs before anything is created, on a new namespace, a deploy, a modify and a scale, and answers `403` with the code `QUOTA_EXCEEDED`.

A node's port opened on the workers is a NodePort with no login, so editing a namespace is not enough to open one: `KUBENDT_EXPOSE_PORTS` keeps it to admins (`admin`, the default), gives it to whoever may edit the namespace (`editor`) or to nobody (`off`), and answers `403` with the code `EXPOSE_REFUSED`, to a deploy that declares ports too. Whoever may edit the namespace may close one. A namespace holds up to `KUBENDT_QUOTA_EXPOSED_PORTS` of them (default `8`, `0` for no limit), admins included.

With `KUBENDT_POD_CPU_REQUEST`, `KUBENDT_POD_MEMORY_REQUEST`, `KUBENDT_POD_CPU_LIMIT` and `KUBENDT_POD_MEMORY_LIMIT` set, every new lab namespace gets a LimitRange with those defaults, so the scheduler counts the pods and one lab cannot starve a worker.

## The options of a namespace

A level says what an account may do in a lab. An option says what the lab lets anybody do, its owner and the admins too. Both are in the **Options** dialog of the namespace, which its guests read, and a new namespace can be made with them set.

### Configuring through KubeNDT

The owner of a namespace turns it off, and on again, in the dialog or with `PUT /namespaces/configuration/{namespace}`. It is for a lab worked on the nodes' own command lines.

Off, `POST /network/configure` refuses a driver's action or a custom command with `403` and the code `CONFIGURATION_OFF`, whoever asks. **Load network conf** is off, and **Edit** lists what is applied without taking any of it away. An interface is still taken down and brought up, a link shaped and its kind changed, and shells, captures, traces, deploy, modify and restart work as before.

What was applied before stays on the nodes and in the history, and a restart puts it back. **Delete history** is there for a lab that is to start again with none.

### The external network

A link to `external` puts a node on an interface of its worker, and so on the network the worker is on. An admin turns those links off in a namespace, and on again, in the dialog or with `PUT /namespaces/external/{namespace}`. The namespace's owner cannot.

Off, a deploy or a modify that adds one is refused to everybody, admins too, with `403` and the code `EXTERNAL_REFUSED`, and the editor does not offer it. The links a lab has already stay as they are. The pods still reach what the cluster's network lets them, through `eth0`.

A namespace has it on unless `KUBENDT_EXTERNAL_LINKS` is `off`, also in the settings, which is what new namespaces start with. The ones there are do not change.

## Private registries

An image KubeNDT cannot get without a credential, such as the XRd one a site builds for itself, comes from a private registry an admin adds under **Private registries** in the Settings page, or with `POST /registries`. The workers are given nothing: a lab that runs one of its images holds the credential while a node of it does, as the pull Secret its pods name.

- **Address.** The registry's host, or a path of it: `registry.example.org/net` is only the images under `net`. There can be several, two paths of one host too, and an image belongs to the longest address that fits it. The address is not changed later, another one is another registry.
- **Credential.** A username and a password or token, tried before it is saved. One that may only read is enough: in GitLab a deploy token with `read_registry`. A new one reaches the labs that use the registry at once. It is never shown again.
- **Images.** The ones the drivers know (`vyos-router`, `xrd-router` and the rest) are looked for by name right under the address, and listed with their tags. Name any other by hand, from the address on: `probe` for all its tags, `probe:2.1` for that one alone. The list says which driver was tried with each and marks the ones none was. It is what is offered, not what is allowed: any image under the address can be used.
- **Who may use it.** Everyone, or some accounts, in the namespaces they own, and some namespaces, whoever works in them. The namespaces of the admins and those with no owner use them all. Anybody else gets a deploy or a modify with one of its images refused, `403` with the code `REGISTRY_REFUSED`, before anything is made.

Taking the access away stops new nodes, not what runs: a node that has the image goes on with it, through restarts and changes, until it is deleted. The same goes for a registry that is deleted, which answers the labs that still use it.

`GET /network/images/{namespace}` lists the images a namespace may use. They are read by the backend and kept for a minute, and **Check** asks the registry again. A backend may not reach a registry the workers do, and then only the images named with their tag are offered. The workers pull over https, and a registry whose certificate is signed by an authority of your own needs that authority in each worker's containerd.

## Passwords and sign-in

- A chosen password has at least eight characters (`KUBENDT_PASSWORD_MIN_LENGTH`), is not the account's name and, on a change, is not the current one. A refusal is `400` with the code `WEAK_PASSWORD`.
- Failed sign-ins are counted per client address and per account. After 8 from one address or 12 on one account within 15 minutes, further attempts get `429` with `Retry-After`. One address alone never locks an account out. The address is the one the UI's nginx and a site's proxy forward (`KUBENDT_TRUSTED_PROXIES`), so users a NAT puts behind one address share that limit. API tokens are not sign-ins and keep working.
- Changing or resetting a password ends the account's sessions. So does disabling it, which also stops its tokens.
- The owner's lost password is reset from the cluster: delete the Secret `kubendt-user-admin` of the system namespace and restart the backend, which sets it from `KUBENDT_ADMIN_PASSWORD` or generates one.
- A session is a signed cookie that holds for the idle and absolute lifetimes of [DEPLOYMENT.md](DEPLOYMENT.md#authentication). The role is read from the account at every request, so a change applies within seconds.

## Sign-in with a provider

Optional, and next to the passwords. With an OpenID Connect provider set up, authentik for one, the login page gains a "Sign in with" button and both ways work. The provider says who somebody is. The account, its namespaces, its levels and its quota stay KubeNDT's.

- **Which account.** The provider's username (the `preferred_username` claim) has to be a KubeNDT username as it comes: lowercase letters, digits and dashes. Nothing is folded, so `Erin.Smith` is refused. A first sign-in creates a plain user with no namespace, or finds the account an admin created for the provider beforehand. The account keeps the provider's identity it was first used by, and another identity under the same name is refused. Until that first use it belongs to whoever signs in under its name, so the provider must not let people pick their own username, which in authentik is a system setting.
- **One way in per account.** An account signs in with a password or with the provider, never both, and a sign-in never takes an account that has a password. An admin moves an account either way from its card: to the provider it loses its password, back it gets a new one, and either way its sessions and API tokens end. The owner keeps its password.
- **Roles.** By default the role is the account's own, changed on the Accounts page. With `KUBENDT_OIDC_ADMIN_GROUP` set the provider's groups decide: its members are admins and the rest users, read at every sign-in, and the role of such an account is not changed in KubeNDT. An account made for the provider or moved to it is a user until its first sign-in. `KUBENDT_OIDC_ACCESS_GROUP` keeps the sign-in to the members of one group, in either case. The levels inside a namespace are always KubeNDT's.
- **What it does not do.** Leaving a group or the provider closes the next sign-in, not an open session or an API token: disable the account to cut it off at once. Signing out of KubeNDT does not sign out of the provider.

The owner sets it on the Settings page, or the environment does (`KUBENDT_OIDC_*` in [DEPLOYMENT.md](DEPLOYMENT.md#authentication)). The provider needs a confidential OpenID Connect client for KubeNDT with the authorization code flow, a key that signs its tokens, the scopes `openid`, `profile` and `email`, and the redirect address `https://<host>/api/auth/sso/callback` (`http://localhost:8080/auth/sso/callback` for a backend run from source). KubeNDT needs back the issuer address, the client ID and the client secret. In authentik that is an OAuth2/OpenID provider with its application, and the issuer is its "OpenID Configuration Issuer".

## API tokens

Each account mints and revokes its tokens and changes its password on its profile page, `/profile`. A token acts as the account that minted it and never above it. It is minted with a session or the password, never with another token. The owner sees and revokes everyone's tokens, an admin those of the plain users, each account its own. Tokens minted before accounts existed are the owner's.

## Where it is kept

Everything is an object of the cluster, readable with `kubectl` and shown by the state browser. So each cluster has its own accounts: a backend switched to another cluster serves that cluster's, and nothing moves from one to the other ([DEPLOYMENT.md](DEPLOYMENT.md#in-the-cluster-or-outside-it)).

| What | Object |
|---|---|
| An account | Secret `kubendt-user-<name>` in the system namespace: password hash or the provider's identity, role, standing, flags, quota |
| An API token | Secret `kubendt-token-<id>` in the system namespace, with its account |
| A namespace's owner and guests | Annotations `kubendt/owner` and `kubendt/access` on the Namespace |
| Whether a namespace may link to the external network | Annotation `kubendt/external` on the Namespace, `off` or not there |
| A private registry | Secret `kubendt-registry-<name>` in the system namespace: address, credential, images and accounts. The namespaces given it carry its name in the annotation `kubendt/registries`, and the labs that use it a pull Secret of the same name |

## The trust model

Access is enforced by KubeNDT's API, and KubeNDT talks to the cluster with one kubeconfig. That sets the limits:

- **Users are trusted people, not tenants.** Lab nodes that route or bridge run privileged. An operator or an editor has a root shell in them, which a determined person can turn into access to the worker. Give accounts to colleagues and students you would give a lab bench to.
- **Labs are not confined from each other on the network.** A pod reaches other namespaces over the cluster network unless the cluster's CNI enforces NetworkPolicies and you write them.
- **Anyone with the kubeconfig is outside all of this.** `kubectl` sees and changes every lab, account and token.
- **A registry's credential is within reach of who breaks out of a lab.** Nobody reads it through KubeNDT, but it is a Secret of the lab's namespace and reaches the worker that pulls. Use one that may only read, and only that registry.
- **Every changing request is logged** by the backend with the account, its level, the method and the path.

## Two users, one lab

Alice has an account that may create namespaces. Bob has a plain one.

1. The admin opens **Accounts**, creates `alice` with "May create namespaces" and `bob` without, and passes each the password shown.
2. Alice signs in, sets her password, creates the namespace `ospf-lab` and deploys a topology into it. Bob signs in and sees no namespaces.
3. Alice opens the namespace menu, picks **Options** and invites `bob` as a `viewer`. Bob now sees `ospf-lab` with its level, opens it, and finds the toolbar disabled.
4. Alice raises Bob to `operator`. He opens shells, captures on a link and runs a trace, but a configure is refused.
5. Alice raises Bob to `editor`. He applies a configuration and restarts a router. Deleting the namespace is still Alice's.

The same from the API, as Alice:

```bash
curl -b cookies.txt -X PUT http://localhost/api/namespaces/access/ospf-lab \
  -H 'Content-Type: application/json' \
  -d '{"owner": "alice", "guests": {"bob": "editor"}}'
```
