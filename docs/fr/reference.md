# Référence de configuration

Cette page rassemble les champs exposés directement par le modèle de configuration actuel.

## Racine

```yaml
admin: ...
listeners: ...
services: ...
routes: ...
directory: ...
```

| Champ       | Type   | Description                  |
| ----------- | ------ | ---------------------------- |
| `admin`     | objet  | serveur d'administration     |
| `listeners` | liste  | points d'entrée              |
| `services`  | liste  | pools réutilisables          |
| `routes`    | liste  | routage HTTP                 |
| `directory` | chaîne | répertoire servi en fallback |

## `admin`

| Champ         | Type    | Description              |
| ------------- | ------- | ------------------------ |
| `enabled`     | booléen | active le listener admin |
| `address`     | chaîne  | adresse d'écoute         |
| `tls`         | objet   | TLS aval admin           |
| `middlewares` | liste   | middlewares admin        |

## `listeners`

| Champ                   | Type          | Description                                      |
| ----------------------- | ------------- | ------------------------------------------------ |
| `name`                  | chaîne        | nom logique, utilisé aussi par `endpoints`       |
| `type`                  | chaîne        | type de listener                                 |
| `address`               | chaîne        | adresse ou chemin de socket                      |
| `read_header_timeout`   | durée         | timeout lecture headers HTTP                     |
| `write_timeout`         | durée         | timeout écriture HTTP                            |
| `idle_timeout`          | durée         | timeout idle HTTP                                |
| `max_connections`       | entier        | limite HTTP active ou TCP acceptée (pas proxy, proxy_tls, mitm ou socks5) |
| `max_request_body_size` | entier        | limite de corps HTTP en octets                   |
| `max_stream_bytes`      | entier        | limite cumulée des flux TCP et tunnels proxy     |
| `trusted_proxies`       | liste de CIDR | CIDR approuvés pour l'extraction de l'IP client depuis les headers transmis |
| `tls`                   | objet         | TLS aval                                         |
| `upstream_tls`          | objet         | magasin CA et vérification TLS amont des proxys |
| `users`                 | mapping/liste | comptes pour proxy/SOCKS5                        |
| `log`                   | booléen       | logging spécifique proxy/SOCKS5                  |
| `proxy`                 | objet         | proxy amont pour les listeners proxy             |
| `backends`              | liste         | backends TCP                                     |
| `routes`                | liste         | routes SNI TCP                                   |
| `initial_bytes`         | liste         | contrôles des premiers octets TCP                |
| `middlewares`           | liste         | middlewares HTTP du listener                     |
| `mock`                  | objet         | scénarios du listener `mock`                     |
| `mocksrv`               | objet         | scénarios et routes du listener `mocksrv`         |

## Types de listener

```text
http
https
dynamic
http3
httpmulti
multi
tcp
unix
unix_tcp
proxy
proxy_tls
mitm
socks5
mock
mocksrv
```

## `tls`

```yaml
tls:
  cert_file: server.crt
  key_file: server.key
  key_passphrase: change-me
  min_version: TLS1.2
  ca_file: clients-ca.crt
  crl_file: clients.crl
  ocsp_url: https://ocsp.example.com
```

| Champ            | Description                                                                                            |
| ---------------- | ------------------------------------------------------------------------------------------------------ |
| `cert_file`      | certificat serveur ou CA de signature pour `dynamic` et `mitm`                                          |
| `key_file`       | clé privée                                                                                             |
| `key_passphrase` | passphrase pour PEM historique ou PKCS#8 chiffré ; clé CA de `dynamic`/`mitm` : PEM historique uniquement |
| `min_version`    | version TLS minimale                                                                                   |
| `ca_file`        | CA des certificats clients pour mTLS                                                                   |
| `crl_file`       | CRL client                                                                                             |
| `ocsp_url`       | URL OCSP client                                                                                        |

`ca_file`, `crl_file` et `ocsp_url` concernent la vérification des certificats
clients mTLS ; ils ne configurent pas la confiance envers un serveur amont.
Pour `dynamic` et `mitm`, `cert_file`/`key_file` sont la CA de signature.

## `listener.upstream_tls`

```yaml
upstream_tls:
  ca_file: upstream-ca-bundle.crt
  insecure: false
```

| Champ      | Type    | Description |
| ---------- | ------- | ----------- |
| `ca_file`  | chaîne  | magasin PEM dédié, utilisé à la place du magasin système pour les connexions TLS amont du listener |
| `insecure` | booléen | désactive la validation de la chaîne et du nom d'hôte du certificat amont |

Ce bloc est accepté pour `proxy`, `proxy_tls` et `mitm`. Il s'applique aux
destinations HTTPS relayées après déchiffrement MITM et aux proxies HTTPS en
cascade. Sans `ca_file`, le magasin système est utilisé. Voir
[Proxy HTTP et SOCKS5](proxies.md#tls-vers-les-destinations-amont).

## `listener.proxy`

```yaml
proxy:
  url: "https://proxy.internal:3128"
  username: proxyuser
  password: change-me
  hosts: ["*.example.com"]
  no_proxy: ["direct.example.com"]
```

| Champ                 | Type   | Description |
| --------------------- | ------ | ----------- |
| `url`                 | chaîne | URL amont `http`, `https` ou `socks5` |
| `username`, `password`| chaîne | identifiants du proxy amont |
| `hosts`               | liste  | motifs de noms d'hôte envoyés via le proxy amont |
| `no_proxy`            | liste  | motifs qui contournent toujours le proxy amont |

Disponible sur les listeners `proxy`, `proxy_tls` et `mitm`.

## `listener.mock` et `listener.mocksrv`

```yaml
mock:
  default:
    response: {status: 200, body: "ok"}
  scenarios:
    found:
      match: {method: GET, path: /items/1}
      response: {status: 200, body: "item"}

mocksrv:
  routes:
    items:
      match: {method: GET, path: /items/:id}
      default:
        status: 200
        body: "item"
```

`mock.default` et chaque scénario sont des `MockScenario` :

| Champ      | Type   | Description |
| ---------- | ------ | ----------- |
| `match`    | objet  | critères facultatifs `method`, `path` et `headers` |
| `response` | objet  | réponse requise (`status`, `headers`, `body`) ou code dynamique `code` |

`match` contient les champs facultatifs `method` (méthode exacte), `path`
(motif de chemin) et `headers` (map nom/valeur). `response` accepte `status`
(200 par défaut), `headers`, `body` ou `code` (source Yaegi pour une réponse
dynamique).

`mocksrv.routes` associe un nom de route à `MockSrvRoute` :

| Champ       | Type   | Description |
| ----------- | ------ | ----------- |
| `match`     | objet  | critères de requête requis |
| `scenarios` | map    | réponses indexées par nom de scénario |
| `default`   | objet  | réponse utilisée par défaut |

`mocksrv.routes` est une map dont chaque valeur contient `match` (avec les
mêmes champs que ci-dessus), `scenarios` (map nom/réponse) et `default`
(réponse facultative).

Les détails de sélection, de code dynamique et de surcharge sont dans
[Listener mock](mock.md).

## `service`

```yaml
services:
  - name: app
    backends:
      - ...
```

| Champ      | Description                       |
| ---------- | --------------------------------- |
| `name`     | nom référencé par `route.service` |
| `backends` | pool de destinations              |

## `route`

```yaml
routes:
  - name: api
    prefix: /api
    strip_prefix: true
    preserve_host: true
    selector: ...
    hosts: [...]
    paths: [...]
    endpoints: [...]
    service: app
    backends: [...]
    middlewares: [...]
```

| Champ           | Description                             |
| --------------- | --------------------------------------- |
| `name`          | nom de route                            |
| `prefix`        | préfixe de chemin                       |
| `strip_prefix`  | retire `prefix` avant l'envoi           |
| `preserve_host` | conserve le Host client vers le backend |
| `selector`      | stratégie de sélection                  |
| `hosts`         | motifs Host                             |
| `paths`         | motifs de chemin                        |
| `endpoints`     | noms des listeners autorisés            |
| `service`       | service partagé                         |
| `backends`      | pool local                              |
| `middlewares`   | middlewares de route                    |

## `selector`

```yaml
selector:
  type: header
  config:
    name: X-Tenant-ID
```

Types reconnus par le factory :

```text
round-robin (ou défaut), roundrobin, rr
random, rand
first-alive, first, alive
header
cookie
ip, source-ip, sourceip, ip-hash, iphash
least-connections, leastconnection, leastconnections, least-connection
power-of-two, poweroftwo, p2c
query, query-param, queryparam
```

`config.name` désigne le header, cookie ou paramètre de requête ; les noms par
défaut sont `Affinity` (header) et `SESSIONID` (cookie/requête). Voir
[Sélection des backends](selectors.md).

## `backend`

| Champ             | Description                                                     |
| ----------------- | --------------------------------------------------------------- |
| `name`            | nom du backend                                                  |
| `url`             | URL HTTP(S), ou `tcp://...` pour TCP                            |
| `timeout`         | timeout de base                                                 |
| `connect_timeout` | timeout de connexion                                            |
| `headers_timeout` | timeout des headers de réponse                                  |
| `idle_timeout`    | timeout des connexions idle                                     |
| `max_connections` | nombre maximal d'utilisations simultanées                       |
| `retries`         | nombre de tentatives supplémentaires sûres, uniquement GET/HEAD |
| `retry_backoff`   | délai initial du backoff exponentiel                            |
| `health_check`    | vérification active facultative de santé du backend             |
| `compression`     | active la négociation gzip amont                                |
| `force_tls`       | active TLS pour les backends TCP                                |
| `tls`             | paramètres TLS amont                                            |
| `auth`            | authentification amont                                          |
| `proxy`           | proxy sortant                                                   |

Le backend accepte aussi `health_check` avec `path`, `interval` et `timeout`.
Les valeurs de durée utilisent la syntaxe Go (par exemple `10s`).

## `backend.tls`

| Champ            | Description                                                |
| ---------------- | ---------------------------------------------------------- |
| `insecure`       | désactive la vérification du certificat                    |
| `server_name`    | SNI / nom vérifié                                          |
| `ca_file`        | CA de confiance supplémentaire                             |
| `key_file`       | clé privée client                                          |
| `cert_file`      | certificat client                                          |
| `key_passphrase` | passphrase de la clé privée client PEM historique ou PKCS#8 chiffrée |

## `backend.auth`

| Champ               | Description               |
| ------------------- | ------------------------- |
| `type`              | `basic`, `token` ou `aws` |
| `username`          | utilisateur Basic         |
| `password`          | mot de passe Basic        |
| `token`             | token                     |
| `header`            | header du token           |
| `prefix`            | préfixe du token          |
| `access_key_id`     | AWS access key            |
| `secret_access_key` | AWS secret                |
| `region`            | région AWS                |
| `service`           | service AWS, par ex. `s3` |

## `backend.proxy`

```yaml
proxy:
  url: "http://proxy.internal:3128"
  username: proxyuser
  password: change-me
```

Le bloc accepte aussi `password`. Pour les backends, seuls `url`,
`username` et `password` sont utilisés ; `hosts`/`no_proxy` sont réservés au
proxy en cascade d'un listener.
L'URL accepte les schémas `http`, `https` et `socks5`.

## `backend.health_check`

| Champ      | Type   | Description |
| ---------- | ------ | ----------- |
| `path`     | chaîne | chemin de contrôle ; `/health` par défaut |
| `interval` | durée  | intervalle entre les contrôles ; `10s` par défaut |
| `timeout`  | durée  | timeout d'un contrôle ; `2s` par défaut |

## `tcp route`

```yaml
routes:
  - name: db
    hosts:
      - "db.example.com"
    tls:
      cert_file: db.crt
      key_file: db.key
    backends:
      - name: db
        url: "tcp://127.0.0.1:5432"
```

Les routes TCP sont définies **dans le listener TCP** et servent au routage SNI.

| Champ      | Type   | Description |
| ---------- | ------ | ----------- |
| `name`     | chaîne | nom logique de la route |
| `hosts`    | liste  | motifs de noms SNI |
| `backends` | liste  | pool TCP utilisé pour ces noms |
| `tls`      | objet  | certificat et clé propres à cette route, facultatifs |

## `initial_bytes`

Chaque élément de la liste accepte `*` pour n'importe quel octet, un nombre
entre 0 et 255, un caractère ASCII unique, ou une liste de valeurs acceptées
pour cet octet. Voir [TCP, TLS et SNI](tcp.md#verifier-les-premiers-octets).

## `middleware`

```yaml
middlewares:
  - name: logging
  - name: rate_limit
    config:
      max_requests: 100
      window: "1m"
```

`config` est une map libre dont les clés dépendent du middleware.
Chaque entrée contient `name` et, facultativement, `config`. Les middlewares de
requête sont configurables sur les listeners et les routes ; les middlewares
qui modifient la réponse sont configurables sur les routes. Voir
[Middlewares](middlewares.md) pour les noms et les clés de configuration.
