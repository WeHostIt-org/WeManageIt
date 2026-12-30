import type { TourLanguage } from "../languages";

export const de: TourLanguage = {
  code: "de",
  card: {
    count: "Schritt {step} von {steps}",
    skip: "Tour überspringen",
    back: "Zurück",
    next: "Weiter",
    done: "Fertig",
    close: "Tour schließen",
    progress: "Fortschritt der Tour",
    keys: "Mit den Pfeiltasten wechseln Sie den Schritt. Esc schließt die Tour. Sie können sie jederzeit über Help wiederholen.",
  },
  banner: {
    question: "Neu bei {page}?",
    about: "Eine Tour von {minutes} Min.: {about}",
    take: "Tour starten",
    later: "Nicht jetzt",
  },
  tours: {
    core: {
      title: "Tour durch die App",
      about: "die Menüs, die Suche, Meldungen und Hilfe.",
      steps: {
        workspaces: {
          title: "Alles hat einen Arbeitsbereich",
          text: "Wählen Sie hier einen Arbeitsbereich, zum Beispiel Infrastructure oder Notifications. Die Seitenleiste zeigt dann seine Seiten.",
        },
        search: {
          title: "Von hier aus alles finden",
          text: "Die Suche umfasst Server, Stacks, Seiten und Befehle, die Sie sehen dürfen. `Ctrl K` öffnet sie auf jeder Seite.",
        },
        "quick-access": {
          title: "Ihre Seiten griffbereit",
          text: "Wählen Sie den Stern neben dem Titel einer Seite, und sie erscheint in Quick Access.",
        },
        notifications: {
          title: "Benachrichtigungen und offene Vorfälle",
          text: "Needs You zeigt Freigaben und offene Vorfälle, die auf Sie warten. Notifications enthält Ihre Alarme und Nachrichten. Welche Sie bekommen und wohin sie noch gehen, legen Sie in [My Notifications](#My%20notifications) fest.",
        },
        help: {
          title: "Hilfe gibt es auf jeder Seite",
          text: "Hier finden Sie Touren, die Willkommensseite und die Dokumentation. Mit **Help Hints** erscheinen Erklärungen direkt neben dem, was sie erklären.",
        },
        account: {
          title: "Ihr Konto",
          text: "Ihr Passwort, die Anmeldung in zwei Schritten, Design und Abstände. Was Sie hier wählen, gilt nur für Sie.",
        },
        "example:Monitors": {
          title: "Eine Seite in Aktion",
          text: "Monitore prüfen eine Website, einen Port oder einen Dienst nach Zeitplan. Jede Zeile zeigt den Zustand und den jüngsten Verlauf.",
        },
        "example:Containers": {
          title: "Eine Seite in Aktion",
          text: "Alle Container aller Server in einer Liste. Öffnen Sie einen, um Protokolle, Auslastung und Einstellungen zu sehen.",
        },
        "example:Backups": {
          title: "Eine Seite in Aktion",
          text: "Richtlinien legen fest, was wann gesichert wird. Jede zeigt ihren letzten Lauf, und Sie können eine Wiederherstellung testen.",
        },
        "example:Flows": {
          title: "Eine Seite in Aktion",
          text: "Ein Flow führt Schritte der Reihe nach aus, nach Zeitplan oder wenn etwas geschieht. Jeder Lauf bewahrt seine Ausgabe auf.",
        },
        "example:Vulnerabilities": {
          title: "Eine Seite in Aktion",
          text: "Bekannte Probleme in Ihren Images und Servern, die schlimmsten zuerst, mit der Version, die sie jeweils behebt.",
        },
        "example:Overview": {
          title: "Eine Seite in Aktion",
          text: "Overview fasst zusammen, was Sie braucht: zuerst Probleme, dann Ihre Server und was sich geändert hat.",
        },
        deeper: {
          title: "Mehr erfahren",
          text: "Die größeren Seiten haben eigene kurze Touren, zu finden unter Help. Dort können Sie auch diese jederzeit wiederholen.",
        },
      },
    },
    pages: {
      title: "Tour durch die wichtigsten Seiten",
      about: "wozu die wichtigsten Seiten da sind.",
      steps: {
        overview: {
          title: "Hier beginnen",
          text: "Overview zeigt zuerst, was Sie braucht: offene Alarme, Freigaben und Server mit einem Problem.",
        },
        servers: {
          title: "Ihre Server",
          text: "Auf jedem Server läuft ein Agent, der sich nach außen mit WeManageIt verbindet. Öffnen Sie einen Server für Auslastung, Container, Protokolle und Updates.",
        },
        stacks: {
          title: "Stacks",
          text: "Ein Stack ist eine Compose-Datei mit ihren Containern. Bearbeiten Sie ihn hier oder halten Sie ihn in Git, und prüfen Sie die Änderung vor dem Ausrollen.",
        },
        monitors: {
          title: "Monitore",
          text: "Monitore prüfen Ihre Websites und Dienste von hier und von Ihren Servern aus. Statusseiten zeigen die Ergebnisse anderen.",
        },
        explore: {
          title: "Messwerte und Protokolle",
          text: "Durchsuchen Sie Protokolle, zeichnen Sie Messwerte und legen Sie Alarmregeln fest. Die Agenten senden die Daten ohne weitere Software.",
        },
        backups: {
          title: "Sicherungen",
          text: "Richtlinien legen fest, was wann und wohin gesichert wird. Ein Wiederherstellungstest zeigt, dass eine Sicherung wirklich funktioniert.",
        },
        automation: {
          title: "Automatisierung",
          text: "Actions führen Ihre Skripte aus, und Flows verbinden sie zu Schritten mit Freigaben. Beide können nach Zeitplan laufen.",
        },
        alerts: {
          title: "Alarme",
          text: "Alles, was schiefgeht, kommt hier an. Wer davon erfährt und auf welchem Weg, bestimmen Sie in den Benachrichtigungsrouten.",
        },
      },
    },
    "page:flows": {
      title: "Tour durch Flows",
      about: "die Liste, den Editor und was einen Flow startet.",
      steps: {
        list: {
          title: "Ihre Flows",
          text: "Jede Karte zeigt, wie der letzte Lauf endete. Öffnen Sie eine, um Schritte, Läufe und frühere Versionen zu sehen.",
        },
        new: {
          title: "Selbst anlegen oder mit einer Vorlage beginnen",
          text: "Einen **Builder Flow** zeichnen Sie auf einer Arbeitsfläche. Der Pfeil neben der Schaltfläche bietet Vorlagen, eine einfachere Gliederung und den Import.",
        },
        triggers: {
          title: "Was einen Flow startet",
          text: "Sie können ihn von Hand, nach Zeitplan, über einen Webhook oder bei einem Ereignis starten. Der Auslöser gehört zum Flow und wird mit ihm gespeichert und versioniert.",
        },
      },
    },
    "page:firewall": {
      title: "Tour durch Firewall",
      about: "die Firewalls der Server, Sperren und Regelsätze.",
      steps: {
        title: {
          title: "Die Firewalls aller Server an einem Ort",
          text: "Overview liest die eigene Firewall jedes Servers. Lässt sich ein Server nicht lesen, steht der Grund in seiner Zeile.",
        },
        tabs: {
          title: "Sperren, Regeln und Erreichbarkeit",
          text: "**Blocks** listet abgewiesene Adressen auf. **Rules** zeigt, was ein Server zulässt. **Exposure** zeigt, was von außen erreichbar ist.",
        },
        rulesets: {
          title: "Regeln sicher ändern",
          text: "**Rule Sets** schreibt nur in die eigene Firewall-Tabelle dieser App. Sie sehen den Unterschied, bevor er angewendet wird.",
        },
      },
    },
    "page:explore": {
      title: "Tour durch Explore",
      about: "wie Sie Messwerte, Protokolle und Traces abfragen.",
      steps: {
        queries: {
          title: "Eine Frage stellen",
          text: "Wählen Sie eine Datenquelle, schreiben Sie eine Abfrage und führen Sie sie aus. Das Ergebnis erscheint passend als Diagramm, Protokollzeilen, Traces oder Tabelle.",
        },
        live: {
          title: "Aktuell halten",
          text: "Wählen Sie, wie oft die Abfragen erneut laufen. Der Zeitraum daneben gilt für alle Abfragen auf der Seite.",
        },
        history: {
          title: "Eine Abfrage wiederfinden",
          text: "Query History bewahrt auf, was Sie ausgeführt haben. Auch die Adresse der Seite enthält die Abfragen, sodass Sie einen Link weitergeben können.",
        },
      },
    },
    "page:backups": {
      title: "Tour durch Backups",
      about: "Richtlinien, Snapshots und das Wiederherstellen.",
      steps: {
        title: {
          title: "Ist alles geschützt?",
          text: "Overview zeigt zuerst fehlgeschlagene und überfällige Sicherungen, dann wie aktuell jede Kopie ist.",
        },
        policies: {
          title: "Wohin, was und wann",
          text: "Fügen Sie unter **Repositories** einen Speicherort hinzu. Eine Richtlinie unter **Policies** legt dann fest, was wie oft gesichert wird.",
        },
        restore: {
          title: "Daten zurückholen",
          text: "**Snapshots** stellt Dateien wieder her, und **Recovery** holt ganze Container und Maschinen zurück. **Coverage** listet auf, was keine Richtlinie sichert.",
        },
      },
    },
    "page:vulnerabilities": {
      title: "Tour durch Vulnerabilities",
      about: "was Sie zuerst beheben und wie Sie es verfolgen.",
      steps: {
        scan: {
          title: "Mit einem Scan beginnen",
          text: "Ein Scan listet die Pakete in den Images eines Servers auf und vergleicht sie mit bekannten Problemen.",
        },
        summary: {
          title: "Das Dringendste zuerst",
          text: "Die Funde sind danach geordnet, wie bald Sie handeln sollten. Das hängt nicht nur vom Schweregrad ab, sondern auch davon, ob ein Problem bei Angriffen genutzt wird und wie erreichbar der Server ist.",
        },
        tabs: {
          title: "Vom Fund zur Behebung",
          text: "**Remediation** plant die Updates. **Exceptions** hält fest, was Sie in Kauf nehmen und bis wann. **Coverage** zeigt, was nie gescannt wurde.",
        },
      },
    },
    tenant: {
      title: "Tour durch den Mandanten",
      about: "die Tabs, Ihr Konto und wo Sie Hilfe bekommen.",
      steps: {
        tabs: {
          title: "Alles steckt in diesen Tabs",
          text: "Jeder Tab ist ein Teil des Mandanten. Sie sehen die, die Ihre Rolle und die Einstellungen Ihres Mandanten vorsehen.",
        },
        notifications: {
          title: "Benachrichtigungen zu diesem Mandanten",
          text: "**Notifications** legt fest, wohin Alarme zu diesem Mandanten gehen.",
        },
        account: {
          title: "Ihr Konto schützen",
          text: "**Your Account** enthält Ihr Passwort und die Anmeldung in zwei Schritten.",
        },
        again: {
          title: "Das war's",
          text: "Sie können die Tour jederzeit über den Tab **Welcome** wiederholen.",
        },
      },
    },
  },
};
