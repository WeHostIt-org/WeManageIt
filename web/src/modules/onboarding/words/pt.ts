import type { TourLanguage } from "../languages";

export const pt: TourLanguage = {
  code: "pt",
  card: {
    count: "Etapa {step} de {steps}",
    skip: "Pular o tour",
    back: "Voltar",
    next: "Avançar",
    done: "Concluir",
    close: "Fechar o tour",
    progress: "Progresso do tour",
    keys: "As setas mudam de etapa. Esc fecha o tour; você pode repeti-lo quando quiser em Help.",
  },
  banner: {
    question: "Primeira vez em {page}?",
    about: "Um tour de {minutes} min: {about}",
    take: "Fazer o tour",
    later: "Agora não",
  },
  tours: {
    core: {
      title: "Tour pelo aplicativo",
      about: "os menus, a busca, os alertas e a ajuda.",
      steps: {
        workspaces: {
          title: "Tudo tem um espaço de trabalho",
          text: "Escolha aqui um espaço de trabalho, como Infrastructure ou Notifications. A barra lateral mostra então as páginas dele.",
        },
        search: {
          title: "Encontre qualquer coisa daqui",
          text: "A busca abrange os servidores, stacks, páginas e comandos que você pode ver. Pressione `Ctrl K` em qualquer página para abri-la.",
        },
        "quick-access": {
          title: "Suas páginas sempre à mão",
          text: "Selecione a estrela ao lado do título de uma página e ela aparece em Quick Access.",
        },
        notifications: {
          title: "Notificações e incidentes abertos",
          text: "Needs You lista as aprovações e os incidentes abertos que esperam por você. Notifications traz seus alertas e mensagens. Escolha quais receber, e para onde mais eles vão, em [My Notifications](#My%20notifications).",
        },
        help: {
          title: "Há ajuda em todas as páginas",
          text: "Os tours, a página de boas-vindas e a documentação ficam aqui. Ative **Help Hints** para ver explicações ao lado do que elas explicam.",
        },
        account: {
          title: "Sua conta",
          text: "Sua senha, o login em duas etapas, o tema e o espaçamento. O que você escolhe vale só para você.",
        },
        "example:Monitors": {
          title: "Uma página em ação",
          text: "Os monitores verificam um site, uma porta ou um serviço em horários programados. Cada linha mostra o estado e o histórico recente.",
        },
        "example:Containers": {
          title: "Uma página em ação",
          text: "Todos os contêineres de todos os servidores em uma só lista. Abra um para ver seus logs, uso e configurações.",
        },
        "example:Backups": {
          title: "Uma página em ação",
          text: "As políticas dizem o que copiar e quando. Cada uma mostra a última execução e permite testar uma restauração.",
        },
        "example:Flows": {
          title: "Uma página em ação",
          text: "Um Flow executa etapas em ordem, em horários programados ou quando algo acontece. Cada execução guarda sua saída.",
        },
        "example:Vulnerabilities": {
          title: "Uma página em ação",
          text: "Problemas conhecidos em suas imagens e servidores, os piores primeiro, com a versão que corrige cada um.",
        },
        "example:Overview": {
          title: "Uma página em ação",
          text: "Overview resume o que precisa de você: primeiro os problemas, depois seus servidores e o que mudou.",
        },
        deeper: {
          title: "Para ir além",
          text: "As páginas maiores têm seus próprios tours curtos, em Help. De lá você também pode repetir este quando quiser.",
        },
      },
    },
    pages: {
      title: "Tour pelas páginas principais",
      about: "para que serve cada página principal.",
      steps: {
        overview: {
          title: "Comece aqui",
          text: "Overview mostra primeiro o que precisa de você: alertas abertos, aprovações e servidores com problemas.",
        },
        servers: {
          title: "Seus servidores",
          text: "Cada servidor executa um agente que se conecta ao WeManageIt. Abra um para ver uso, contêineres, logs e atualizações.",
        },
        stacks: {
          title: "Stacks",
          text: "Uma stack é um arquivo Compose com seus contêineres. Edite-a aqui ou mantenha-a no Git, e revise as mudanças antes de implantar.",
        },
        monitors: {
          title: "Monitores",
          text: "Os monitores verificam seus sites e serviços daqui e dos seus servidores. As páginas de status mostram os resultados para outras pessoas.",
        },
        explore: {
          title: "Métricas e logs",
          text: "Pesquise logs, desenhe métricas e crie regras de alerta. Os agentes enviam os dados sem outro software.",
        },
        backups: {
          title: "Backups",
          text: "As políticas dizem o que copiar, quando e para onde. Um teste de restauração mostra que o backup funciona de verdade.",
        },
        automation: {
          title: "Automação",
          text: "As Actions executam seus scripts, e os Flows os unem em etapas com aprovações. Os dois podem seguir uma programação.",
        },
        alerts: {
          title: "Alertas",
          text: "Tudo o que dá errado chega aqui. Escolha quem fica sabendo, e como, nas rotas de notificação.",
        },
      },
    },
    "page:flows": {
      title: "Tour por Flows",
      about: "a lista, o editor e o que inicia um Flow.",
      steps: {
        list: {
          title: "Seus Flows",
          text: "Cada cartão mostra como terminou a última execução. Abra um para ver etapas, execuções e versões anteriores.",
        },
        new: {
          title: "Crie um ou comece de um modelo",
          text: "Um **Builder Flow** é desenhado em uma tela. A seta ao lado do botão traz modelos, um esquema mais simples e a importação.",
        },
        triggers: {
          title: "O que inicia um Flow",
          text: "Você pode executá-lo à mão, em horários programados, por um webhook ou quando algo acontece aqui. O gatilho faz parte do Flow, então é salvo e versionado com ele.",
        },
      },
    },
    "page:firewall": {
      title: "Tour por Firewall",
      about:
        "os firewalls dos servidores, os bloqueios e os conjuntos de regras.",
      steps: {
        title: {
          title: "O firewall de cada servidor em um só lugar",
          text: "Overview lê o firewall próprio de cada servidor. Quando um servidor não pode ser lido, a linha dele diz por quê.",
        },
        tabs: {
          title: "Bloqueios, regras e exposição",
          text: "**Blocks** lista os endereços recusados. **Rules** mostra o que um servidor permite. **Exposure** mostra o que pode ser alcançado de fora.",
        },
        rulesets: {
          title: "Mudar regras com segurança",
          text: "**Rule Sets** escreve apenas na tabela de firewall deste aplicativo. Você vê a diferença antes que ela seja aplicada.",
        },
      },
    },
    "page:explore": {
      title: "Tour por Explore",
      about: "como consultar métricas, logs e traces.",
      steps: {
        queries: {
          title: "Faça uma pergunta",
          text: "Escolha uma fonte de dados, escreva uma consulta e execute-a. O resultado aparece na forma mais adequada: um gráfico, linhas de log, traces ou uma tabela.",
        },
        live: {
          title: "Mantenha tudo atualizado",
          text: "Escolha de quanto em quanto tempo as consultas se repetem. O período ao lado vale para todas as consultas da página.",
        },
        history: {
          title: "Encontre uma consulta de novo",
          text: "Query History guarda o que você executou. O endereço da página também contém as consultas, então você pode compartilhar um link.",
        },
      },
    },
    "page:backups": {
      title: "Tour por Backups",
      about: "as políticas, os snapshots e a restauração.",
      steps: {
        title: {
          title: "Está tudo protegido?",
          text: "Overview mostra primeiro os backups com falha e atrasados, depois o quanto cada cópia é recente.",
        },
        policies: {
          title: "Onde, o quê e quando",
          text: "Adicione um lugar para salvar em **Repositories**. Uma política em **Policies** diz então o que é salvo e com que frequência.",
        },
        restore: {
          title: "Recuperar seus dados",
          text: "**Snapshots** restaura arquivos, e **Recovery** traz de volta contêineres e máquinas inteiros. **Coverage** lista o que nenhuma política salva.",
        },
      },
    },
    "page:vulnerabilities": {
      title: "Tour por Vulnerabilities",
      about: "o que corrigir primeiro e como acompanhar.",
      steps: {
        scan: {
          title: "Comece com uma varredura",
          text: "Uma varredura lista os pacotes das imagens de um servidor e os compara com problemas conhecidos.",
        },
        summary: {
          title: "O mais urgente primeiro",
          text: "Os achados são agrupados pela urgência de agir. Isso depende de o problema estar sendo usado em ataques e de quanto o servidor está exposto, não só da gravidade.",
        },
        tabs: {
          title: "Do achado à correção",
          text: "**Remediation** planeja as atualizações. **Exceptions** registra o que você aceita e até quando. **Coverage** mostra o que nunca foi verificado.",
        },
      },
    },
    tenant: {
      title: "Tour pelo locatário",
      about: "as abas, sua conta e onde pedir ajuda.",
      steps: {
        tabs: {
          title: "Tudo está nestas abas",
          text: "Cada aba é uma parte do locatário. Você vê as que o seu papel e as configurações do locatário permitem.",
        },
        notifications: {
          title: "Notificações sobre este locatário",
          text: "**Notifications** diz para onde vão os alertas deste locatário.",
        },
        account: {
          title: "Mantenha sua conta segura",
          text: "**Your Account** tem sua senha e o login em duas etapas.",
        },
        again: {
          title: "É isso",
          text: "Repita este tour quando quiser na aba **Welcome**.",
        },
      },
    },
  },
};
