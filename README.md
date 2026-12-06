# Intercambio navideño

Sorteo de intercambio + listas de deseos donde puedes apartar regalos sin que el dueño de la lista se entere.

Go + SQLite (driver puro Go, sin CGO). Un solo binario con plantillas embebidas.

## Correr local

    go run .                      # http://localhost:8080, crea intercambio.db
    go test ./...

Variables: `ADDR` (default `:8080`), `DB_PATH` (default `intercambio.db`),
`BASE_URL` (opcional, p. ej. `https://intercambio.midominio.mx`, para generar los links absolutos).

## Modelo de acceso

Sin cuentas: cada participante recibe un link con un token aleatorio de 128 bits
(`/p/{token}`), y el organizador recibe su propio link de panel (`/admin/{token}`).

Reglas de visibilidad (todas en `Store.ListItems`, ver `store_test.go`):
- el dueño de una lista nunca sabe qué está apartado;
- los demás ven "apartado", pero nunca por quién (si no, se deduce el sorteo);
- quien apartó un regalo ve si el dueño lo editó o lo borró después;
- el panel de organizador no muestra el sorteo ni los regalos apartados.

## Deploy en Fly.io

### Desde el dashboard de Fly

El repo está conectado a la app `intercambio-navideno` desde el dashboard de Fly
(Launch from GitHub). Para desplegar: "Deploy now" en el dashboard, o activa
"Deploy on push" en los settings de la app. GitHub Actions sólo corre las pruebas.

### Manual

`fly.toml` ya está listo (región Querétaro, volumen en `/data`, se apaga sola sin tráfico).

    fly launch --copy-config --no-deploy   # acepta el fly.toml existente; cambia el nombre de app si está tomado
    fly volumes create data --region qro --size 1
    fly deploy --ha=false                  # UNA sola máquina: SQLite vive en un volumen local

Importante: no escales a más de una máquina. Cada volumen es independiente, así que
dos máquinas tendrían dos bases de datos distintas.

Respaldo de la base:

    fly ssh sftp get /data/intercambio.db ./respaldo.db

Si usas dominio propio: `fly certs add intercambio.tudominio.mx`, apunta el CNAME
y define `BASE_URL` en `fly.toml` para que los links de WhatsApp salgan con ese dominio.
