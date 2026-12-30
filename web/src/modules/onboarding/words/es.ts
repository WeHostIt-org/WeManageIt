import type { TourLanguage } from "../languages";

export const es: TourLanguage = {
  code: "es",
  card: {
    count: "Paso {step} de {steps}",
    skip: "Omitir la visita",
    back: "Atrás",
    next: "Siguiente",
    done: "Listo",
    close: "Cerrar la visita",
    progress: "Progreso de la visita",
    keys: "Las flechas cambian de paso. Esc cierra la visita; puede repetirla cuando quiera desde Help.",
  },
  banner: {
    question: "¿Es nuevo en {page}?",
    about: "Una visita de {minutes} min: {about}",
    take: "Hacer la visita",
    later: "Ahora no",
  },
  tours: {
    core: {
      title: "Visita a la aplicación",
      about: "los menús, la búsqueda, las alertas y la ayuda.",
      steps: {
        workspaces: {
          title: "Todo tiene su espacio de trabajo",
          text: "Elija aquí un espacio de trabajo, como Infrastructure o Notifications. La barra lateral muestra entonces sus páginas.",
        },
        search: {
          title: "Encuentre cualquier cosa desde aquí",
          text: "La búsqueda abarca los servidores, stacks, páginas y comandos que usted puede ver. Pulse `Ctrl K` en cualquier página para abrirla.",
        },
        "quick-access": {
          title: "Tenga sus páginas a mano",
          text: "Seleccione la estrella junto al título de una página y esta aparecerá en Quick Access.",
        },
        notifications: {
          title: "Notificaciones e incidentes abiertos",
          text: "Needs You reúne las aprobaciones y los incidentes abiertos que le esperan. Notifications contiene sus alertas y mensajes. Elija cuáles recibe, y a dónde más llegan, en [My Notifications](#My%20notifications).",
        },
        help: {
          title: "Hay ayuda en cada página",
          text: "Aquí están las visitas, la página de bienvenida y la documentación. Active **Help Hints** para ver explicaciones junto a lo que explican.",
        },
        account: {
          title: "Su cuenta",
          text: "Su contraseña, el inicio de sesión en dos pasos, el tema y el espaciado. Lo que elija solo le afecta a usted.",
        },
        "example:Monitors": {
          title: "Una página en acción",
          text: "Los monitores comprueban un sitio web, un puerto o un servicio de forma programada. Cada fila muestra su estado y su historial reciente.",
        },
        "example:Containers": {
          title: "Una página en acción",
          text: "Todos los contenedores de todos los servidores en una sola lista. Abra uno para ver sus registros, su uso y su configuración.",
        },
        "example:Backups": {
          title: "Una página en acción",
          text: "Las políticas indican qué copiar y cuándo. Cada una muestra su última ejecución y permite probar una restauración.",
        },
        "example:Flows": {
          title: "Una página en acción",
          text: "Un Flow ejecuta pasos en orden, de forma programada o cuando ocurre algo. Cada ejecución conserva su salida.",
        },
        "example:Vulnerabilities": {
          title: "Una página en acción",
          text: "Problemas conocidos en sus imágenes y servidores, los peores primero, con la versión que corrige cada uno.",
        },
        "example:Overview": {
          title: "Una página en acción",
          text: "Overview resume lo que requiere su atención: primero los problemas, después sus servidores y lo que ha cambiado.",
        },
        deeper: {
          title: "Para saber más",
          text: "Las páginas más grandes tienen sus propias visitas cortas, en Help. Desde ahí también puede repetir esta cuando quiera.",
        },
      },
    },
    pages: {
      title: "Visita a las páginas principales",
      about: "para qué sirve cada página principal.",
      steps: {
        overview: {
          title: "Empiece aquí",
          text: "Overview muestra primero lo que requiere su atención: alertas abiertas, aprobaciones y servidores con algún problema.",
        },
        servers: {
          title: "Sus servidores",
          text: "En cada servidor hay un agente que se conecta hacia WeManageIt. Abra uno para ver su uso, contenedores, registros y actualizaciones.",
        },
        stacks: {
          title: "Stacks",
          text: "Un stack es un archivo Compose con sus contenedores. Edítelo aquí o guárdelo en Git, y revise los cambios antes de desplegarlo.",
        },
        monitors: {
          title: "Monitores",
          text: "Los monitores comprueban sus sitios y servicios desde aquí y desde sus servidores. Las páginas de estado muestran los resultados a los demás.",
        },
        explore: {
          title: "Métricas y registros",
          text: "Busque en los registros, dibuje métricas y cree reglas de alerta. Los agentes envían los datos sin más software.",
        },
        backups: {
          title: "Copias de seguridad",
          text: "Las políticas indican qué copiar, cuándo y a dónde. Una prueba de restauración demuestra que la copia funciona de verdad.",
        },
        automation: {
          title: "Automatización",
          text: "Las Actions ejecutan sus scripts y los Flows los unen en pasos con aprobaciones. Ambos pueden ejecutarse de forma programada.",
        },
        alerts: {
          title: "Alertas",
          text: "Todo lo que falla llega aquí. Elija quién se entera, y cómo, en las rutas de notificación.",
        },
      },
    },
    "page:flows": {
      title: "Visita a Flows",
      about: "la lista, el editor y lo que inicia un Flow.",
      steps: {
        list: {
          title: "Sus Flows",
          text: "Cada tarjeta muestra cómo terminó la última ejecución. Abra una para ver sus pasos, ejecuciones y versiones anteriores.",
        },
        new: {
          title: "Cree uno o parta de una plantilla",
          text: "Un **Builder Flow** se dibuja en un lienzo. La flecha junto al botón ofrece plantillas, un esquema más sencillo y la importación.",
        },
        triggers: {
          title: "Qué inicia un Flow",
          text: "Puede ejecutarlo a mano, de forma programada, desde un webhook o cuando ocurre algo aquí. El desencadenante forma parte del Flow, así que se guarda y se versiona con él.",
        },
      },
    },
    "page:firewall": {
      title: "Visita a Firewall",
      about:
        "los firewalls de los servidores, los bloqueos y los conjuntos de reglas.",
      steps: {
        title: {
          title: "El firewall de cada servidor en un solo lugar",
          text: "Overview lee el firewall propio de cada servidor. Si uno no se puede leer, su fila dice por qué.",
        },
        tabs: {
          title: "Bloqueos, reglas y exposición",
          text: "**Blocks** enumera las direcciones rechazadas. **Rules** muestra lo que permite un servidor. **Exposure** muestra lo que se puede alcanzar desde fuera.",
        },
        rulesets: {
          title: "Cambiar reglas con seguridad",
          text: "**Rule Sets** escribe solo en la tabla de firewall propia de esta aplicación. Usted ve la diferencia antes de que se aplique.",
        },
      },
    },
    "page:explore": {
      title: "Visita a Explore",
      about: "cómo consultar métricas, registros y trazas.",
      steps: {
        queries: {
          title: "Haga una pregunta",
          text: "Elija un origen de datos, escriba una consulta y ejecútela. El resultado se muestra como mejor le va: un gráfico, líneas de registro, trazas o una tabla.",
        },
        live: {
          title: "Manténgalo al día",
          text: "Elija cada cuánto se repiten las consultas. El intervalo de tiempo que hay al lado se aplica a todas las consultas de la página.",
        },
        history: {
          title: "Recupere una consulta",
          text: "Query History conserva lo que ha ejecutado. La dirección de la página también contiene las consultas, así que puede compartir un enlace.",
        },
      },
    },
    "page:backups": {
      title: "Visita a Backups",
      about: "las políticas, las instantáneas y la restauración.",
      steps: {
        title: {
          title: "¿Está todo protegido?",
          text: "Overview muestra primero las copias fallidas y atrasadas, y después lo reciente que es cada copia.",
        },
        policies: {
          title: "Dónde, qué y cuándo",
          text: "Añada un lugar donde guardar en **Repositories**. Una política en **Policies** indica entonces qué se guarda y con qué frecuencia.",
        },
        restore: {
          title: "Recuperar los datos",
          text: "**Snapshots** restaura archivos y **Recovery** recupera contenedores y máquinas enteros. **Coverage** enumera lo que ninguna política guarda.",
        },
      },
    },
    "page:vulnerabilities": {
      title: "Visita a Vulnerabilities",
      about: "qué corregir primero y cómo hacer el seguimiento.",
      steps: {
        scan: {
          title: "Empiece con un análisis",
          text: "Un análisis enumera los paquetes de las imágenes de un servidor y los compara con problemas conocidos.",
        },
        summary: {
          title: "Lo más urgente primero",
          text: "Los hallazgos se agrupan según lo pronto que conviene actuar. Eso depende de si el problema se usa en ataques y de lo expuesto que está el servidor, no solo de su gravedad.",
        },
        tabs: {
          title: "Del hallazgo a la corrección",
          text: "**Remediation** planifica las actualizaciones. **Exceptions** registra lo que usted acepta y hasta cuándo. **Coverage** muestra lo que nunca se ha analizado.",
        },
      },
    },
    tenant: {
      title: "Visita al inquilino",
      about: "las pestañas, su cuenta y dónde pedir ayuda.",
      steps: {
        tabs: {
          title: "Todo está en estas pestañas",
          text: "Cada pestaña es una parte del inquilino. Usted ve las que le dan su rol y la configuración del inquilino.",
        },
        notifications: {
          title: "Notificaciones sobre este inquilino",
          text: "**Notifications** indica a dónde van las alertas de este inquilino.",
        },
        account: {
          title: "Mantenga su cuenta segura",
          text: "**Your Account** contiene su contraseña y el inicio de sesión en dos pasos.",
        },
        again: {
          title: "Eso es todo",
          text: "Repita la visita cuando quiera desde la pestaña **Welcome**.",
        },
      },
    },
  },
};
