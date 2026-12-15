<img src=".github/readme/portada.png" width="100%" alt="SALE. Módulos hechos por ti: dale algo más a cada pago.">

# Escanea y Llévatelo

Un módulo de SALE para tiendas: el cliente escanea sus productos con la cámara de su celular y paga sin hacer fila.

- **Cliente:** escanea o escribe los códigos, ve su total y paga con SALE. Si prefiere pasar a caja, le enseña un QR con su carrito.
- **Caja:** carga ese QR, suma productos con un lector USB o con la cámara, da los descuentos que solo da el equipo y cobra lo que es "Solo en caja".
- **Dueño:** arma su catálogo escaneando, con nombre y foto sugeridos por Open Food Facts, y lleva existencias. También ve sus ventas, qué parte de sus cobros pasa por autocobro, cuántos clientes regresan y, en la puerta, si un folio ya pagó.

Hasta dónde llega el contrato de SALE, y qué hace el módulo donde no llega: **[FRONTERA.md](FRONTERA.md)**.

Está hecho desde la plantilla [sale-modulo](https://github.com/sale-mx/sale-modulo). Lo de abajo explica cómo correrlo.

**[Empieza](#empieza)** · **[Comandos](#comandos)** · **[Publicar](#para-publicarlo)** · **[El contrato](kit/contract/README.md)**

<img src=".github/readme/pasos.png" width="100%" alt="1. Tu módulo dice cuánto. 2. SALE manda el cobro. 3. SALE te avisa que ya pagaron.">

## Empieza

Necesitas [Docker](https://www.docker.com), [Go 1.27](https://go.dev), [Node 24](https://nodejs.org) y [pnpm](https://pnpm.io).

1. Crea tu repositorio con el botón **Use this template** y clónalo.
2. Instala las pruebas: `cd e2e && pnpm install && cd ..`
3. Corre `make dev` y abre **http://localhost:8780**.

> [!NOTE]
> Si antes corriste otro módulo con `make dev` en esta computadora, corre `make stop` primero: comparten la base y goose saltaría la migración 00002.

La cámara usa `@zxing/library` 0.21.3 (MIT): Chromium en Linux no ofrece `BarcodeDetector` y la CSP bloquea WebAssembly.

El fixture QR de caja se regenera con `node e2e/fixtures/make-qr.cjs`: ZXing lo codifica con corrección M y ffmpeg lo convierte a Y4M.

En ese tablero pagas como cliente, aceptas el cobro como si fueras el banco, entras como comercio y ves cada evento que recibe tu módulo.

## Hazlo tuyo con Claude

<img src=".github/readme/claude.gif" width="100%" alt="Claude Code: tú lo dices, Claude lo hace. La mascota de Claude Code arma cuatro módulos en un celular: un menú, una reserva con anticipo, una tarjeta de sellos y un lector de códigos de barras para la caja.">

Copia este prompt, pégalo en [Claude Code](https://claude.com/claude-code) y cambia la última línea por tu idea:

```text
Ayúdame a crear un módulo para SALE a partir de esta plantilla:
https://github.com/sale-mx/sale-modulo

Si todavía no la tengo en esta carpeta, crea mi repositorio desde ella y clónalo.
Antes de empezar lee README.md, CLAUDE.md y kit/contract/capabilities.md, y trabaja como dicen.

Lo que quiero: [describe tu idea con tus palabras]
```

Primero te dice si se puede. Luego lo planea contigo, lo construye con pruebas y lo revisa.

## O hazlo a mano

| Dónde               | Qué                                                                                  |
| ------------------- | ------------------------------------------------------------------------------------ |
| `sale.module.json`  | La ficha: nombre, ícono, pantallas y cómo te buscan. **Cambia el `id`**              |
| `internal/escanea/` | El módulo: lógica, pantallas y pruebas                                               |
| `migrations/`       | Sus tablas                                                                           |
| `e2e/`              | Pruebas de punta a punta contra SALE dev                                             |
| `kit/contract/`     | El contrato. Empieza por [lo que se puede y lo que no](kit/contract/capabilities.md) |
| `kit/sale/`         | Piezas listas: firma, eventos, pantallas, estilos                                    |

¿Otro lenguaje? También: el contrato es solo HTTP. Conserva `kit/`, `dev/`, `e2e/` y `sale.module.json`, escucha en el puerto 8782 y publica tu ficha. En el `Makefile` cambia lo que corren `run`, `check`, `test` y `audit`, y en `.github/actions/preparar` cambia Go por lo tuyo. `make e2e` te dice si cumples el contrato.

### Que se vea bien en cualquier ancho

Tu pantalla se acomoda sola al marco donde la abre SALE: de **320 a 1440 px** de ancho, y bajito si giran el teléfono.
`ui/sale.css` ya deja textos y campos en una columna que no se estira. Para usar todo el ancho pon `class="full"` en `body`, y `class="columns"` en una lista para repartirla en columnas. Lo demás, con `@media (min-width: …)`: ahí mide el marco, no la ventana.
`expectFits`, en `e2e/sale.ts`, falla si algo se sale por un lado.

## Comandos

| Comando         | Para qué                                                                      |
| --------------- | ----------------------------------------------------------------------------- |
| `make dev`      | Levanta SALE y tu módulo. `Ctrl+C` y otra vez `make run` para ver tus cambios |
| `make check`    | Formato y errores comunes                                                     |
| `make test`     | Pruebas de tu servidor                                                        |
| `make conforme` | Revisa el contrato, con `make dev` corriendo                                  |
| `make registro` | Registra tu módulo ya publicado con la llave que te dio SALE                  |
| `make e2e`      | Contrato y pagos completos en un navegador                                    |
| `make audit`    | Vulnerabilidades en dependencias                                              |
| `make kit`      | Trae la última versión del kit                                                |
| `make stop`     | Apaga SALE y olvida los datos de prueba                                       |

`make conforme` revisa la ficha y el ícono como SALE, menos lo que solo ve el registro: que el `id` y el nombre estén libres y que tu dirección sea https en internet. En `make dev` tu módulo sale como verificado y hecho por SALE; en SALE de verdad empieza "No verificado" y con tu nombre.

## Siempre al día

Cada día, la acción **actualizar** de tu repositorio busca una versión nueva del kit y de SALE. Si tus pruebas pasan, la guarda en `main`. Si no pasan, no cambia nada y GitHub te avisa.

> [!IMPORTANT]
> Por eso **no edites `kit/`**: se reemplaza completo.

## Para publicarlo

1. Que pasen `make check`, `make test`, `make e2e` y `make audit`.
2. Prepara dónde publicarlo: el `Dockerfile`, con https y PostgreSQL 18 o más nuevo. Antes de cada versión corre `/server migrate`.
3. Completa la ficha para que los comercios te encuentren: un `icon.png` cuadrado (de 128 a 512 px, hasta 256 KB), tu página (`website`), hasta 10 palabras con las que te buscarían (`keywords`) y los giros para los que sirves (`business_types`; sin ninguno, sirves a cualquier negocio).
4. Pide una **llave de registro** a [sale@crucerlabs.com](mailto:sale@crucerlabs.com). Sirve para un módulo, una vez, y vence a los 30 días. Dile también cuál es tu negocio en SALE: es el que podrá probarlo.
5. Publícalo con las direcciones de SALE de [kit/produccion.env](kit/produccion.env), tu `MODULE_DATABASE_URL` y `SALE_MODULE_SECRET`. En este último pon por ahora un secreto provisional tuyo (`whsec_` y base64, por ejemplo `echo "whsec_$(openssl rand -base64 32)"`). No uses el de `dev/env.sh`: es público y cualquiera podría mandarte pagos falsos.
6. Corre `make registro DIRECCION=<la de tu módulo>` y pega la llave: te contesta el **secreto** una sola vez.
7. Cambia el provisional por ese secreto en `SALE_MODULE_SECRET` de tu servidor. **Nunca lo pongas en el repositorio.**

Entra como **No verificado**: lo ven tu negocio y los que SALE le asigne a tu cuenta de creador. Cuando SALE revisa el código, los datos que guarda y los servicios que usa, lo verifica y lo ven todos. Solo aprueba módulos que cumplen [lo que permite la ley](kit/contract/legal.md). Si SALE quita un negocio de tu lista, se le apaga y deja de mandarte sus eventos.

Si después cambias la ficha (nombre, ícono, pantallas, eventos o lo que pides), publícala y pide a SALE que la apruebe, al mismo correo: hasta entonces usa la que ya tiene. Desde que lo pides hasta que la aplica, no la vuelvas a publicar, y no quites ni muevas rutas. Si cambias de dirección o se filtra tu secreto, también se lo pides por ahí. **Nunca mandes una llave ni un secreto** por correo, en un issue ni en el chat. Todo esto, en [Cambiar la ficha](kit/contract/README.md#cambiar-la-ficha).

> [!NOTE]
> Por ahora las llaves son solo por invitación.

## Licencia

El código es [MIT](LICENSE). El nombre, el logo y las ilustraciones de SALE no están incluidos (tampoco las imágenes de `.github/readme/`: quítalas del README de tu módulo), y SALE compilado (`ghcr.io/sale-mx/sale-dev`) es solo para desarrollar y probar módulos.

Claude, su logo y su mascota son marcas de Anthropic. SALE no está afiliado a Anthropic ni cuenta con su respaldo.
