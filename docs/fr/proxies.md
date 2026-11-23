# Proxy HTTP et SOCKS5

GORP peut fonctionner comme **proxy sortant** en plus de son rôle de reverse proxy.

## Proxy HTTP

```yaml
listeners:
  - name: proxy
    type: proxy
    address: ":3128"
```

Pour une requête HTTP, le client doit envoyer une URL absolue :

```bash
curl -x http://127.0.0.1:3128 http://example.com/
```

Pour HTTPS, le client utilise généralement `CONNECT` :

```bash
curl -x http://127.0.0.1:3128 https://example.com/
```

Le proxy crée alors un tunnel TCP vers la destination demandée.

## Proxy MITM

Le type `mitm` déchiffre les tunnels HTTPS au lieu de les relayer comme des
tunnels TCP opaques. Configurez la CA de signature dans `tls` ; les clients
doivent lui faire confiance. Les middlewares du listener sont exécutés sur
chaque requête HTTP relayée, y compris les requêtes HTTPS déchiffrées. La
connexion déchiffrée utilise HTTP/1.1. Le client doit fournir un SNI ; GORP
génère un certificat par hostname, valable 24 heures, et conserve au plus
1 024 certificats en cache par listener.

```yaml
listeners:
  - name: inspect-proxy
    type: mitm
    address: ":3128"
    tls:
      cert_file: "/etc/gorp/ca/ca.crt"
      key_file: "/etc/gorp/ca/ca.key"
      key_passphrase: "change-me"
    middlewares:
      - name: add_request_headers
        config:
          headers:
            X-Intercepted-By: gorp
```

Les middlewares s'appliquent aux requêtes à l'intérieur du tunnel, pas à la
requête CONNECT elle-même. N'installez la CA que sur les clients autorisés à
être inspectés.

## TLS vers les destinations amont

Les connexions TLS amont établies par les listeners `proxy`, `proxy_tls` et
`mitm` utilisent par défaut le magasin de confiance système. Cela couvre les
requêtes HTTPS déchiffrées par `mitm` et les connexions aux proxies HTTPS en
cascade ; les tunnels CONNECT opaques de `proxy` et `proxy_tls` restent relayés
sans inspection TLS. Pour utiliser un magasin spécifique à la place,
configurez `upstream_tls.ca_file` :

```yaml
listeners:
  - name: inspect-proxy
    type: mitm
    address: ":3128"
    tls:
      cert_file: "/etc/gorp/mitm/ca.crt"
      key_file: "/etc/gorp/mitm/ca.key"
    upstream_tls:
      ca_file: "/etc/gorp/upstream/private-ca-bundle.crt"
```

Le fichier PEM configuré devient l'unique magasin de confiance pour les
connexions TLS amont, y compris vers un proxy HTTPS en cascade. `insecure: true`
désactive la validation du certificat amont (chaîne et nom d'hôte) ; utilisez
cette option uniquement pour les tests ou dans un environnement contrôlé.
Exemple : `upstream_tls: { insecure: true }`.

`max_request_body_size` limite les bodies des requêtes HTTP reçues par
`proxy`, `proxy_tls` et `mitm`. Pour limiter le trafic des tunnels `CONNECT`
opaques (`proxy` et `proxy_tls`) ou SOCKS5, utilisez `max_stream_bytes` : le
total des octets dans les deux sens est compté par tunnel, puis la connexion
est fermée lorsque la limite est atteinte. L'absence du paramètre ou la valeur
`0` désactive cette limite.

## Authentifier le proxy

```yaml
listeners:
  - name: proxy
    type: proxy
    address: ":3128"
    users:
      alice: "secret"
      bob: "password"
```

Les utilisateurs peuvent également être écrits sous forme de liste YAML :

```yaml
users:
  - alice: "secret"
  - bob: "password"
```

Le client doit utiliser `Proxy-Authorization: Basic ...`.

## Journaliser le proxy

```yaml
listeners:
  - name: proxy
    type: proxy
    address: ":3128"
    log: true
```

## Proxy HTTP sous TLS

```yaml
listeners:
  - name: secure-proxy
    type: proxy_tls
    address: ":3129"
    tls:
      cert_file: proxy.crt
      key_file: proxy.key
    users:
      alice: "secret"
```

`proxy_tls` chiffre le transport entre le client et le proxy. Le proxy lui-même ne termine pas l'authentification client par certificat dans ce mode : la configuration TLS de ce listener utilise le certificat et la clé serveur.

## Proxy en cascade

Un proxy HTTP peut transmettre ses connexions à un autre proxy :

```yaml
listeners:
  - name: proxy
    type: proxy
    address: ":3128"
    proxy:
      url: "http://proxy-upstream.internal:8080"
      username: proxyuser
      password: change-me
      hosts:
        - "*.example.com"
        - "*.internal"
      no_proxy:
        - "direct.example.com"
```

Le proxy amont peut utiliser `http`, `https` ou `socks5`.

`hosts` et `no_proxy` sont des listes de motifs glob appliqués au hostname de
destination (sans port), sans distinction entre majuscules et minuscules.
`hosts` sélectionne les destinations envoyées au proxy amont ; `no_proxy` prend
priorité et envoie directement les hostnames correspondants. Si `hosts` est
absent ou vide, toutes les destinations passent par le proxy amont, sauf celles
de `no_proxy`. Les jokers `*`, `?` et les classes comme `[a-z]` sont acceptés.
Le comportement est identique pour les requêtes HTTP et les tunnels `CONNECT`.
La même configuration est disponible sur `proxy_tls` et `mitm`.

## SOCKS5

```yaml
listeners:
  - name: socks
    type: socks5
    address: ":1080"
```

Le listener accepte les requêtes SOCKS5 `CONNECT` vers IPv4, IPv6 et noms DNS.

Test avec curl :

```bash
curl --socks5-hostname 127.0.0.1:1080 https://example.com/
```

## Authentifier SOCKS5

```yaml
listeners:
  - name: socks
    type: socks5
    address: ":1080"
    users:
      - alice: "secret"
```

Si des utilisateurs sont configurés, GORP attend l'authentification SOCKS5 username/password. Sinon, le mode sans authentification est utilisé lorsque le client le propose.

## Attention à la différence reverse proxy / forward proxy

Dans un reverse proxy HTTP classique :

```text
client ---> GORP ---> backend configuré
```

Dans un forward proxy :

```text
client ---> GORP ---> destination choisie par le client
```

Le listener `proxy` est donc à protéger sérieusement. Un proxy ouvert sur Internet peut devenir un relais d'accès à des destinations internes.
