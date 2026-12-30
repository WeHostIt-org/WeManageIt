import type { TourLanguage } from "../languages";

export const fr: TourLanguage = {
  code: "fr",
  card: {
    count: "Étape {step} sur {steps}",
    skip: "Passer la visite",
    back: "Retour",
    next: "Suivant",
    done: "Terminer",
    close: "Fermer la visite",
    progress: "Progression de la visite",
    keys: "Les flèches changent d'étape. Échap ferme la visite, que vous pouvez rejouer à tout moment depuis Help.",
  },
  banner: {
    question: "Vous découvrez {page}\u00a0?",
    about: "Une visite de {minutes} min\u00a0: {about}",
    take: "Faire la visite",
    later: "Pas maintenant",
  },
  tours: {
    core: {
      title: "Visite de l'application",
      about: "les menus, la recherche, les alertes et l'aide.",
      steps: {
        workspaces: {
          title: "Tout a son espace de travail",
          text: "Choisissez ici un espace de travail, comme Infrastructure ou Notifications. La barre latérale affiche alors ses pages.",
        },
        search: {
          title: "Trouvez tout depuis ici",
          text: "La recherche couvre les serveurs, les stacks, les pages et les commandes que vous avez le droit de voir. Appuyez sur `Ctrl K` depuis n'importe quelle page pour l'ouvrir.",
        },
        "quick-access": {
          title: "Gardez vos pages à portée de main",
          text: "Sélectionnez l'étoile à côté du titre d'une page pour la retrouver dans Quick Access.",
        },
        notifications: {
          title: "Notifications et incidents ouverts",
          text: "Needs You regroupe les approbations et les incidents ouverts qui vous attendent. Notifications contient vos alertes et vos messages. Choisissez ce que vous recevez, et par quels autres canaux, dans [My Notifications](#My%20notifications).",
        },
        help: {
          title: "L'aide est sur chaque page",
          text: "Vous trouverez ici les visites, la page d'accueil et la documentation. Activez **Help Hints** pour voir les explications à côté de ce qu'elles expliquent.",
        },
        account: {
          title: "Votre compte",
          text: "Votre mot de passe, la connexion en deux étapes, le thème et l'espacement. Vos choix ne concernent que vous.",
        },
        "example:Monitors": {
          title: "Une page en action",
          text: "Les moniteurs vérifient un site, un port ou un service à intervalles réguliers. Chaque ligne montre son état et son historique récent.",
        },
        "example:Containers": {
          title: "Une page en action",
          text: "Tous les conteneurs de tous les serveurs dans une seule liste. Ouvrez-en un pour voir ses journaux, son utilisation et ses réglages.",
        },
        "example:Backups": {
          title: "Une page en action",
          text: "Les stratégies disent quoi sauvegarder et quand. Chacune montre sa dernière exécution et permet de tester une restauration.",
        },
        "example:Flows": {
          title: "Une page en action",
          text: "Un Flow exécute des étapes dans l'ordre, selon un calendrier ou quand un événement se produit. Chaque exécution conserve sa sortie.",
        },
        "example:Vulnerabilities": {
          title: "Une page en action",
          text: "Les problèmes connus de vos images et de vos serveurs, les plus graves d'abord, avec la version qui corrige chacun.",
        },
        "example:Overview": {
          title: "Une page en action",
          text: "Overview résume ce qui demande votre attention, d'abord les problèmes, puis vos serveurs et ce qui a changé.",
        },
        deeper: {
          title: "Pour aller plus loin",
          text: "Les grandes pages ont leur propre visite courte, dans Help. Vous pouvez aussi y rejouer celle-ci à tout moment.",
        },
      },
    },
    pages: {
      title: "Visite des pages principales",
      about: "à quoi sert chacune des pages principales.",
      steps: {
        overview: {
          title: "Commencez ici",
          text: "Overview montre d'abord ce qui demande votre attention, c'est-à-dire les alertes ouvertes, les approbations et les serveurs en difficulté.",
        },
        servers: {
          title: "Vos serveurs",
          text: "Chaque serveur exécute un agent qui se connecte vers WeManageIt. Ouvrez-en un pour voir son utilisation, ses conteneurs, ses journaux et ses mises à jour.",
        },
        stacks: {
          title: "Stacks",
          text: "Une stack est un fichier Compose avec ses conteneurs. Modifiez-la ici ou gardez-la dans Git, et relisez les changements avant de la déployer.",
        },
        monitors: {
          title: "Moniteurs",
          text: "Les moniteurs vérifient vos sites et vos services depuis ici et depuis vos serveurs. Les pages d'état montrent les résultats aux autres.",
        },
        explore: {
          title: "Métriques et journaux",
          text: "Cherchez dans les journaux, tracez des métriques et créez des règles d'alerte. Les agents envoient les données sans autre logiciel.",
        },
        backups: {
          title: "Sauvegardes",
          text: "Les stratégies disent quoi sauvegarder, quand et où. Un test de restauration montre qu'une sauvegarde fonctionne vraiment.",
        },
        automation: {
          title: "Automatisation",
          text: "Les Actions exécutent vos scripts, et les Flows les relient en étapes avec des approbations. Les deux peuvent suivre un calendrier.",
        },
        alerts: {
          title: "Alertes",
          text: "Tout ce qui va mal arrive ici. Choisissez qui est prévenu, et comment, dans les routes de notification.",
        },
      },
    },
    "page:flows": {
      title: "Visite de Flows",
      about: "la liste, l'éditeur et ce qui démarre un Flow.",
      steps: {
        list: {
          title: "Vos Flows",
          text: "Chaque carte montre comment la dernière exécution s'est terminée. Ouvrez-en une pour voir ses étapes, ses exécutions et ses versions précédentes.",
        },
        new: {
          title: "Créez-en un ou partez d'un modèle",
          text: "Un **Builder Flow** se dessine sur un canevas. La flèche à côté du bouton propose des modèles, un plan plus simple et l'importation.",
        },
        triggers: {
          title: "Ce qui démarre un Flow",
          text: "Vous pouvez le lancer à la main, selon un calendrier, par un webhook ou quand un événement se produit ici. Le déclencheur fait partie du Flow, il est donc enregistré et versionné avec lui.",
        },
      },
    },
    "page:firewall": {
      title: "Visite de Firewall",
      about: "les pare-feu des serveurs, les blocages et les jeux de règles.",
      steps: {
        title: {
          title: "Le pare-feu de chaque serveur au même endroit",
          text: "Overview lit le pare-feu propre à chaque serveur. Quand un serveur ne peut pas être lu, sa ligne dit pourquoi.",
        },
        tabs: {
          title: "Blocages, règles et exposition",
          text: "**Blocks** liste les adresses refusées. **Rules** montre ce qu'un serveur autorise. **Exposure** montre ce qui est joignable de l'extérieur.",
        },
        rulesets: {
          title: "Changer les règles sans risque",
          text: "**Rule Sets** n'écrit que dans la table de pare-feu propre à cette application. Vous voyez la différence avant qu'elle soit appliquée.",
        },
      },
    },
    "page:explore": {
      title: "Visite d'Explore",
      about: "comment interroger les métriques, les journaux et les traces.",
      steps: {
        queries: {
          title: "Posez une question",
          text: "Choisissez une source de données, écrivez une requête et lancez-la. Le résultat prend la forme qui lui convient, un graphique, des lignes de journal, des traces ou un tableau.",
        },
        live: {
          title: "Restez à jour",
          text: "Choisissez à quelle fréquence les requêtes sont relancées. La période indiquée à côté s'applique à toutes les requêtes de la page.",
        },
        history: {
          title: "Retrouvez une requête",
          text: "Query History garde ce que vous avez lancé. L'adresse de la page contient aussi les requêtes, vous pouvez donc transmettre un lien.",
        },
      },
    },
    "page:backups": {
      title: "Visite de Backups",
      about: "les stratégies, les instantanés et la restauration.",
      steps: {
        title: {
          title: "Tout est-il protégé\u00a0?",
          text: "Overview montre d'abord les sauvegardes échouées et en retard, puis la fraîcheur de chaque copie.",
        },
        policies: {
          title: "Où, quoi et quand",
          text: "Ajoutez un lieu de stockage sous **Repositories**. Une stratégie sous **Policies** dit ensuite ce qui est sauvegardé, et à quelle fréquence.",
        },
        restore: {
          title: "Récupérer vos données",
          text: "**Snapshots** restaure des fichiers, et **Recovery** ramène des conteneurs et des machines entiers. **Coverage** liste ce qu'aucune stratégie ne sauvegarde.",
        },
      },
    },
    "page:vulnerabilities": {
      title: "Visite de Vulnerabilities",
      about: "ce qu'il faut corriger d'abord, et comment le suivre.",
      steps: {
        scan: {
          title: "Commencez par une analyse",
          text: "Une analyse liste les paquets des images d'un serveur et les compare aux problèmes connus.",
        },
        summary: {
          title: "Le plus urgent d'abord",
          text: "Les résultats sont groupés selon le délai pour agir. Il dépend de l'utilisation du problème dans des attaques et de l'exposition du serveur, pas seulement de sa gravité.",
        },
        tabs: {
          title: "Du constat à la correction",
          text: "**Remediation** planifie les mises à jour. **Exceptions** consigne ce que vous acceptez, et jusqu'à quand. **Coverage** montre ce qui n'a jamais été analysé.",
        },
      },
    },
    tenant: {
      title: "Visite du locataire",
      about: "les onglets, votre compte et où demander de l'aide.",
      steps: {
        tabs: {
          title: "Tout est dans ces onglets",
          text: "Chaque onglet est une partie du locataire. Vous voyez ceux que votre rôle et les réglages de votre locataire vous donnent.",
        },
        notifications: {
          title: "Notifications de ce locataire",
          text: "**Notifications** indique où vont les alertes de ce locataire.",
        },
        account: {
          title: "Protégez votre compte",
          text: "**Your Account** contient votre mot de passe et la connexion en deux étapes.",
        },
        again: {
          title: "C'est tout",
          text: "Rejouez cette visite à tout moment depuis l'onglet **Welcome**.",
        },
      },
    },
  },
};
