# Middlewares

Les middlewares permettent de modifier une requête, de contrôler l'accès ou de modifier la réponse.

## Où les placer ?

### Listener

```yaml
listeners:
  - name: https
    type: https
    address: ":443"
    middlewares:
      - name: logging
```

Le middleware est appliqué à toutes les routes de ce listener.

### Route

```yaml
routes:
  - name: admin
    prefix: "/admin"
    middlewares:
      - name: basic_auth
        config:
          users:
            admin: change-me
    backends:
      - name: app
        url: "http://127.0.0.1:8000"
```

Les middlewares de réponse sont configurés au niveau route.

## Authentification Basic

```yaml
- name: basic_auth
  config:
    realm: "Restricted"
    users:
      alice: "secret"
      bob: "password"
```

Le client doit fournir `Authorization: Basic ...`. En cas d'échec, GORP renvoie `401` et `WWW-Authenticate`.

## Authentification Digest

```yaml
- name: digest_auth
  config:
    realm: "Restricted"
    users:
      alice: "secret"
    nonce_timeout: "5m"
```

Le mécanisme utilise Digest avec `MD5` et `qop="auth"`. Le nonce expire selon `nonce_timeout` (5 minutes par défaut).

## Authentification par token

```yaml
- name: token_auth
  config:
    realm: "API"
    tokens:
      - "token-one"
      - "token-two"
    header: "Authorization"
    prefix: "Bearer "
```

Le header et le préfixe peuvent être personnalisés :

```yaml
header: "X-API-Key"
prefix: ""
```

## OpenID Connect / JWT

```yaml
- name: auth_openid
  config:
    issuer: "https://issuer.example.com"
    audience: "api://default"
    algorithm: "RS256"
    header: "Authorization"
    prefix: "Bearer "
    remove_header: false
    keys:
      - |
        -----BEGIN PUBLIC KEY-----
        ...
        -----END PUBLIC KEY-----
```

Le middleware vérifie la structure JWT, l'algorithme, la signature, `exp`, `nbf`, `iss` et `aud` selon les paramètres fournis.

Si `keys` est absent, GORP tente de récupérer les clés publiques via le fournisseur configuré.

Pour activer également la connexion interactive des navigateurs, ajoutez `client_id` et `redirect_uri` :

```yaml
- name: auth_openid
  config:
    issuer: "https://openid.example.com"
    audience: "api://default"
    client_id: "id-222222"
    client_secret: "..." # facultatif pour un client public PKCE ; ne pas versionner sa vraie valeur
    redirect_uri: "https://app.example.com/oidc/callback"
    callback_path: "/oidc/callback" # facultatif ; chemin vu par le middleware après strip_prefix
    cookie_name: "gorp_oidc_session" # facultatif
```

Le fournisseur doit exposer `/.well-known/openid-configuration` avec ses endpoints d'autorisation et de jeton. L'URI de callback doit être enregistrée chez le fournisseur et correspondre à une route GORP protégée par ce middleware. Si la route applique `strip_prefix`, indiquez dans `callback_path` le chemin restant après suppression du préfixe. Pour une requête `GET` acceptant `text/html`, GORP utilise Authorization Code + PKCE, valide l'ID token et crée un cookie de session `HttpOnly`, `Secure` et `SameSite=Lax`, expirant avec le jeton. Après connexion, la page initialement demandée est rechargée. Le cookie n'est pas transmis au backend ; son ID token est fourni comme Bearer token, sauf si `remove_header: true`.

Les appels sans session qui n'acceptent pas `text/html` continuent à recevoir `401 Unauthorized`. `SameSite=Lax` ne remplace pas les protections CSRF de l'application pour les opérations qui modifient des données. En production, utilisez des URI HTTPS et protégez `client_secret` comme tout autre secret de configuration.

## Liste blanche IP

```yaml
- name: ip_whitelist
  config:
    sources:
      - "10.0.0.0/8"
      - "192.168.10.0/24"
```

Une adresse qui ne correspond à aucun CIDR reçoit `403 Forbidden`.

Par défaut, le middleware vérifie l'adresse du pair réseau dans `RemoteAddr`.
Pour utiliser l'adresse client transmise par un load balancer, configurez
`trusted_proxies` sur ce listener HTTP. Les headers de forwarding sont ignorés
si le pair immédiat n'est pas approuvé ; voir
[Limites et timeouts HTTP](./listeners.md#limites-et-timeouts-http).

## Filtrage des méthodes HTTP

### Autoriser une liste de méthodes

```yaml
- name: method_allow_list
  config:
    methods:
      - GET
      - POST
```

Seules les méthodes listées sont transmises au middleware suivant. Toute autre
méthode reçoit `405 Method Not Allowed` et un header `Allow` contenant la liste
configurée.

### Interdire une liste de méthodes

```yaml
- name: method_deny_list
  config:
    methods:
      - DELETE
      - TRACE
```

Les méthodes listées reçoivent `403 Forbidden`; les autres continuent dans la
chaîne de middlewares. Les noms de méthodes sont comparés exactement, comme
défini par HTTP.

## Rate limiting

```yaml
- name: rate_limit
  config:
    max_requests: 100
    window: "1m"
```

Le compteur est local au processus et indexé par IP source. Une fois le quota dépassé, la réponse est `429 Too Many Requests`. Si `trusted_proxies` est configuré sur le listener, l'adresse IP client résolue est utilisée ; sinon, c'est l'adresse du pair réseau.

Pour limiter seulement certains chemins :

```yaml
- name: rate_limit
  config:
    max_requests: 20
    window: "1m"
    extensions:
      - "/api/*"
      - "*.json"
```

Le nom `extensions` est historique : il s'agit en réalité de motifs de chemin wildcard.

Valeurs par défaut : `100` requêtes par `60s`.

## Corrélation

```yaml
- name: correlation_id
  config:
    type: uuidV7
```

Types acceptés : `uuid`, `uuidV4`, `uuidV6`, `uuidV7`.

Le middleware ajoute `X-Correlation-Id` si le client ne l'a pas fourni et le renvoie également dans la réponse.

Pour que le logger utilise cet identifiant, placez `correlation_id` avant `logging`.

## Logging

```yaml
- name: logging
```

Aliases : `log`, `logger`.

Le logger écrit la méthode, l'URI, l'adresse distante, le statut HTTP, la
durée, la route, le backend et l'identifiant de corrélation éventuel. Le
journal ne lit ni ne met en mémoire tampon le corps de la requête ou de la
réponse : le transfert en streaming est conservé.

## Distributed tracing

```yaml
- name: distributed_tracing
```

Aliases : `tracing`, `trace_context`.

Le middleware lit et propage le header W3C `traceparent`. Il crée un nouveau Span ID et transmet un nouveau `traceparent` au backend.

Il ne transmet pas les spans à un collecteur : il assure seulement la création et la propagation du contexte.

## Headers de requête

### Ajouter

```yaml
- name: add_request_headers
  config:
    headers:
      X-Source: gorp
```

### Remplacer

```yaml
- name: set_request_headers
  config:
    headers:
      X-Source: gorp
```

### Modifier

```yaml
- name: modify_request_headers
  config:
    headers:
      User-Agent: gorp
```

### Supprimer

```yaml
- name: remove_request_headers
  config:
    headers:
      - Accept
      - X-Debug
```

Les valeurs des headers doivent être des chaînes.

## CORS

Sans configuration, le middleware conserve le comportement permissif historique : il ajoute les en-têtes CORS et répond directement `200` aux requêtes `OPTIONS`.

```yaml
- name: cors
```

Pour activer une politique configurable, fournissez une liste d'origines autorisées. Les motifs `https://*.example.com` autorisent les sous-domaines, mais pas `example.com` lui-même. Les options omises n'accordent aucun en-tête de requête personnalisé et utilisent les méthodes courantes par défaut.

```yaml
- name: cors
  config:
    origins:
      - https://app.example.com
      - https://*.trusted.example
    methods: [GET, POST, PUT, DELETE]
    headers: [Authorization, Content-Type, X-Request-ID]
    expose_headers: [X-Request-ID]
    credentials: true
    max_age: 600
```

`max_age` est exprimé en secondes. Les prévols (`OPTIONS` avec `Access-Control-Request-Method`) non autorisés reçoivent `403`. Une requête réelle provenant d'une origine non autorisée continue vers le backend, mais sans en-tête `Access-Control-Allow-Origin`. `credentials` vaut `false` par défaut et ne peut pas être combiné avec l'origine `*`. Configurez explicitement les origines pour utiliser le mode configurable.

## Préfixer le chemin

```yaml
- name: add_prefix
  config:
    prefix: "/internal"
```

Le préfixe est ajouté à `r.URL.Path` avant la suite de la chaîne.

Pour supprimer un préfixe correspondant du chemin transmis au backend :

```yaml
- name: remove_prefix
  config:
    prefix: "/internal"
```

Le préfixe est retiré uniquement s'il est présent au début du chemin. Si le
chemin devient vide, il est remplacé par `/`.

## Réécrire le chemin avec une expression régulière

```yaml
- name: rewrite_path
  config:
    regex: "^/legacy/(.*)$"
    replacement: "/api/${1}"
```

Le motif est une expression régulière Go (syntaxe RE2). Toutes ses correspondances dans le chemin sont remplacées ; les groupes se référencent avec `$1` ou `${nom}`. Le query string n'est pas modifié. La route ayant déjà été sélectionnée, cette réécriture ne change que le chemin transmis au backend et ne déclenche pas une autre route.

## Redirections

`redirect` renvoie une redirection au client sans appeler le backend. Les codes
acceptés sont `301`, `302`, `303`, `307` et `308`. Il faut configurer un `host`,
une paire `regex`/`replacement`, ou les deux. La query string est conservée.

Redirection d'une route avec préfixe et réécriture du chemin :

```yaml
- name: redirect
  config:
    status: 302
    regex: "^/old/(.*)$"
    replacement: "/new/${1}"
```

Redirection d'une route sélectionnée par `Host`, avec remplacement du host et
du chemin :

```yaml
routes:
  - name: old-domain
    hosts:
      - "old.example.com"
    middlewares:
      - name: redirect
        config:
          status: 308
          host: "www.example.com"
          regex: "^/old/(.*)$"
          replacement: "/new/${1}"
    backends:
      - name: unused-for-redirect
        url: "http://127.0.0.1:8000"
```

Lorsqu'un `host` cible est défini, le schéma `http` ou `https` est repris de la
connexion entrante. La route est sélectionnée avant les middlewares : la
réécriture ne déclenche donc pas une nouvelle route. L'ordre des middlewares
compte, car une redirection utilise le chemin produit par ceux qui la précèdent.

## Délai artificiel

```yaml
- name: delay
  config:
    duration: "250ms"
```

Pratique pour les tests et la simulation de latence.

## Secure access

```yaml
- name: secure_access
  config:
    path: "/unlock"
    key: "long-secret"
    redirect: "/"
    duration: "15m"
```

Une requête vers `/unlock` obtient un cookie signé, puis les requêtes suivantes utilisant ce cookie peuvent passer.

Le cookie est lié à l'User-Agent. Sans cookie valide, le middleware renvoie `410 Gone`.

## OpenAPI

```yaml
- name: openapi
  config:
    file: "/etc/gorp/openapi.yaml"
```

Le contrat est chargé lors de la construction de la configuration. Un contrat invalide fait échouer le chargement.

Les requêtes sont contrôlées selon le chemin, la méthode, les paramètres et le corps. Une opération inexistante peut produire `404` ou `405`, tandis qu'une requête non conforme peut produire `400`.

Le fichier peut également être référencé via HTTP(S) ou `file://`.

**Ce middleware ne préserve pas le mode streaming des corps de requête** lorsqu'une opération OpenAPI déclare un `requestBody` et que la requête contient un corps : le validateur lit le corps entier en mémoire pour le valider, puis le reconstruit depuis cette mémoire avant de transmettre la requête au backend. La mémoire utilisée dépend donc de la taille du corps. Configurez `max_request_body_size` pour borner cette taille ; sans cette option, le body peut être entièrement chargé en mémoire.

## Middleware Go dynamique

### Requête

```yaml
- name: dynamic_request
  config:
    code: |
      package dynamic

      import "net/http"

      func Middleware(next http.Handler) http.Handler {
          return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
              r.Header.Set("X-From-Dynamic", "true")
              next.ServeHTTP(w, r)
          })
      }
```

### Réponse

```yaml
- name: dynamic_response
  config:
    code: |
      package dynamic

      import "net/http"

      func Middleware(response *http.Response) error {
          response.Header.Set("X-From-Dynamic", "true")
          return nil
      }
```

Le code est interprété avec Yaegi au chargement de la configuration. Une erreur de syntaxe, de compilation ou de signature fait échouer cette configuration.

Le comportement streaming dépend du code fourni. Un middleware de requête peut consommer ou mettre en mémoire tampon `r.Body` ; un middleware de réponse peut lire ou remplacer `response.Body`. Ces middlewares ne préservent le streaming que si leur code ne consomme pas le body avant de continuer ou ne le remplace pas par une version mise en mémoire.

> Un middleware dynamique exécute du code fourni par la configuration. Traitez donc le fichier de configuration comme du code privilégié.

## Compatibilité du mode streaming

En dehors d'OpenAPI et du code dynamique décrit ci-dessus, les middlewares intégrés ne lisent pas et ne mettent pas en mémoire tampon les bodies. Les middlewares de requête intégrés agissent sur les headers, l'URL, les métadonnées ou l'accès ; les middlewares de réponse intégrés agissent sur les headers ou enveloppent le body. `logging` et `response_throttle` conservent le transfert en streaming.

## Middlewares de réponse

### Ajouter / définir / modifier

```yaml
- name: add_response_headers
  config:
    headers:
      X-Backend: application
```

Les variantes sont :

- `add_response_headers` ;
- `set_response_headers` ;
- `modify_response_headers` ;
- `remove_response_headers`.

### Préfixer Location

```yaml
- name: add_location_prefix
  config:
    prefix: "/private"
```

### Remplacer l'hôte de Location

```yaml
- name: set_location_host
  config:
    host: "public.example.com"
```

Les URLs relatives ne sont pas modifiées par `set_location_host`.

### Affinité de réponse

```yaml
routes:
  - name: app
    selector:
      type: header
      config:
        name: "X-Gorp-Backend-Affinity"
    middlewares:
      - name: response_affinity
        config:
          header: "X-Gorp-Backend-Affinity"
          with_cookie: true
    backends:
      - name: app-1
        url: "http://127.0.0.1:8001"
      - name: app-2
        url: "http://127.0.0.1:8002"
```

Si le backend n'a pas déjà défini le header, GORP crée un marqueur opaque correspondant au backend sélectionné. Par défaut (`with_cookie: false`), il l'ajoute au header ; le client doit alors le renvoyer dans le header de ses requêtes suivantes. Avec `with_cookie: true`, GORP émet plutôt un cookie portant le même nom que `header`. Le cookie est `HttpOnly`, `SameSite=Lax` et de chemin `/`, et le navigateur le renvoie automatiquement.

Le nom du header ou du cookie est configurable via `header` ; sa valeur par défaut est `X-Gorp-Backend-Affinity`. Si la réponse du backend contient déjà le header ou le cookie correspondant, GORP le conserve. Pour le mode cookie, configurez le selector `cookie` avec le même nom. Ce middleware ne peut pas modifier le routage de la requête en cours, puisque le backend est sélectionné avant la réception de sa réponse.

```yaml
selector:
  type: cookie
  config:
    name: "X-Gorp-Backend-Affinity"
```

## Limiter le débit des réponses

```yaml
- name: response_throttle
  config:
    bytes_per_second: 1024
```

Le corps de chaque réponse du backend est transmis en streaming, à raison du nombre d'octets par seconde configuré. Ce middleware se configure sur une route.
