// The list of every shortcut, as a panel of its own.
//
// The palette teaches the shortcuts of what is selected, one command at a
// time; this is the other half — all of them at once, including the ones no
// command carries because they only exist inside a text area. It is static on
// purpose: a shortcut is a fact about the keyboard handlers, not about the
// instance, so there is nothing to ask the server.

import { escapeHTML } from "./api.js";

const $ = (id) => document.getElementById(id);

const el = { panel: $("shortcuts"), body: $("shortcuts-body") };

const MAC = /Mac|iPhone|iPad/.test(navigator.platform);

// "Ctrl" is the key a Mac does not have: ⌘ stands in for it there, and Alt is
// the Option key.
const KEYS = MAC ? { Ctrl: "⌘", Alt: "⌥", Maj: "⇧", Retour: "⌫" } : { Ctrl: "Ctrl", Alt: "Alt", Maj: "Maj" };

// A chord is written with "+", and a choice between two with " / ".
const GROUPS = [
  { title: "Partout", rows: [
    ["Ctrl+K", "Palette : tout chercher, toute commande"],
    ["/", "La même, d'une main"],
    ["Ctrl+Maj+?", "Cette liste"],
    ["Ctrl+,", "Réglages"],
    ["T", "Thème clair / sombre"],
    ["Échap", "Fermer le dernier panneau ouvert, un par appui, jusqu'à l'accueil"],
    ["Alt+U / Alt+L", "Dans tout champ où l'on écrit : la sélection en majuscules / minuscules (aussi Ctrl+Maj+U / L, hors Linux)"],
    ["Alt+← / Alt+→", "Revenir à la place précédente / suivante : un projet, un objet (aussi les boutons de la souris)"],
  ] },
  { title: "L'accueil", rows: [
    ["↑ / ↓", "Parcourir les projets"],
    ["Entrée", "Ouvrir le projet choisi"],
    ["Échap", "Vider la recherche"],
  ] },
  { title: "Le flow", rows: [
    ["F", "Ajuster à l'écran"],
    ["C", "Centrer sur l'objet sélectionné"],
    ["← / →", "Sélectionner l'étape en amont / en aval ; sur une zone, la zone qui l'alimente / qu'elle alimente"],
    ["↑ / ↓", "Sélectionner l'objet, ou la zone, au-dessus / au-dessous"],
    ["R", "Recharger depuis DSS"],
    ["L", "Cadrer le lineage de l'objet"],
    ["I", "Isoler le lineage, ou en sortir"],
    ["Maj+L", "Lineage des colonnes du dataset sélectionné — d'une recipe : celui qu'elle écrit —, ou le refermer"],
    ["H", "Changements récents"],
    ["A", "Scénarios du projet"],
    ["V", "Variables du projet"],
    ["Q", "Console SQL : écrire une requête et l'envoyer à Snowflake"],
  ] },
  { title: "À la souris, sur le flow", rows: [
    ["Molette", "Zoomer autour du pointeur"],
    ["Maj+clic", "Ajouter ou enlever un objet, ou une zone, de la sélection"],
    ["Maj+glisser", "Sélectionner tout ce que le cadre touche"],
    ["Double-clic", "Centrer sur l'objet, ouvrir la zone sur la carte, ajuster si c'est le fond ; sur le nom d'une bande, le renommer"],
    ["Clic droit", "Le menu de l'objet ou de la zone"],
  ] },
  { title: "Le lineage des colonnes", rows: [
    ["F", "Ajuster les tables à l'écran"],
    ["Maj+L / Échap", "Revenir au flow"],
  ] },
  { title: "L'objet sélectionné", rows: [
    ["E", "Éditer le code de la recipe"],
    ["Maj+E", "Ouvrir la recipe à côté de l'éditeur, en lecture seule, pour la comparer ou en copier un bout ; elle y reste quand l'éditeur change de recipe"],
    ["F2", "Renommer la recipe ou le dataset (aussi un clic sur son nom en haut du panneau)"],
    ["S", "Réglages de la recipe ou du dataset, ou stockage de la sélection"],
    ["D", "Premières lignes du dataset"],
    ["Maj+Q", "Interroger la table Snowflake du dataset dans la console SQL"],
    ["N / Maj+N", "Nouvelle recipe / nouveau dataset"],
    ["B", "Construire cet objet"],
    ["Maj+B", "Construire ce qui manque en amont"],
    ["Alt+B", "Tout reconstruire en amont (à confirmer)"],
    ["Suppr / Retour", "Supprimer l'objet ou la sélection (à confirmer)"],
  ] },
  { title: "Les lignes d'un dataset", rows: [
    ["Clic", "Sur le numéro d'une ligne : la voir en fiche"],
    ["↑ / ↓", "Ligne précédente / suivante dans la fiche (aussi K / J)"],
    ["Échap", "Fermer la fiche, le filtre ou la comparaison, puis le panneau"],
  ] },
  { title: "Les champs de code", rows: [
    ["Tab / Maj+Tab", "Indenter / désindenter les lignes touchées"],
    ["Entrée", "Garder l'indentation ; après une parenthèse, ouvrir un bloc ; devant la fermante, la ramener au niveau de son ouvrante"],
    ["Ctrl+← / →", "Mot précédent / suivant (a.col_name : trois arrêts) ; avec Maj, étendre la sélection"],
    ["Ctrl+Retour / Suppr", "Effacer jusqu'au début / à la fin du mot"],
    ["( [ { ' \"", "Fermer la paire, ou entourer la sélection"],
    ["Retour", "Entre une paire vide, effacer les deux"],
    ["Ctrl+Z", "Annuler, une paire de parenthèses d'un coup"],
    ["Ctrl+Maj+Z / Ctrl+Y", "Rétablir"],
    ["Ctrl+F / Ctrl+H", "Rechercher / remplacer (éditeur de recipe, console) ; la recipe lue à côté se cherche, sans remplacer"],
    ["Entrée / Maj+Entrée", "Dans la recherche : résultat suivant / précédent (aussi F3 / Maj+F3)"],
    ["Alt+C / W / R", "Dans la recherche : casse, mot entier, expression régulière"],
    ["Ctrl+Alt+Entrée", "Dans la recherche : tout remplacer"],
  ] },
  { title: "Plusieurs curseurs", rows: [
    ["Alt+clic", "Ajouter un curseur, ou retirer celui du clic (éditeur de recipe, console)"],
    ["Alt+Maj+↑ / ↓", "Ajouter un curseur sur la ligne au-dessus / au-dessous (aussi Ctrl+Alt+↑ / ↓, hors GNOME)"],
    ["Alt+Maj+glisser", "Tracer une colonne de curseurs"],
    ["Ctrl+D", "Sélectionner le mot, puis chacune de ses occurrences suivantes"],
    ["Alt+Entrée", "Dans la recherche : un curseur sur chaque résultat"],
    ["Échap", "Revenir à un seul curseur ; saisie, effacement, collage et déplacements valent pour tous, un Ctrl+Z les annule d'un coup"],
  ] },
  { title: "L'éditeur de recipe", rows: [
    ["Ctrl+S", "Enregistrer (l'éditeur ne le fait pas tout seul)"],
    ["Ctrl+Entrée", "Exécuter la requête"],
    ["Ctrl+Maj+F", "Formater le SQL"],
    ["Ctrl+Espace", "Proposer une complétion"],
    ["↑ / ↓", "Parcourir les propositions"],
    ["Entrée / Tab", "Prendre la proposition"],
    ["Échap", "Fermer la complétion, la carte du linter, puis l'éditeur"],
  ] },
  { title: "La console SQL", rows: [
    ["Ctrl+Entrée", "Exécuter — la sélection seule s'il y en a une"],
    ["Ctrl+Maj+F", "Formater le SQL"],
    ["Ctrl+Espace", "Proposer une complétion : les tables du projet sur la connexion"],
    ["Échap", "Fermer la complétion, l'historique, le résultat, puis la console"],
    ["Ctrl+J", "Ouvrir ou fermer la console, de n'importe où"],
  ] },
  { title: "Scénarios et variables", rows: [
    ["Ctrl+S", "Enregistrer le code d'une étape, ou les variables"],
    ["Tab", "Indenter"],
  ] },
  { title: "La palette", rows: [
    ["> @ ! : # * $", "Commandes, datasets, recipes, colonnes, projets, scénarios, code"],
    ["Tab / Maj+Tab", "Passer au type de résultat suivant / précédent"],
    ["↑ / ↓", "Parcourir les résultats"],
    ["Entrée", "Ouvrir le résultat choisi"],
    ["Maj+Entrée", "Allumer sur le flow tout ce qui répond"],
  ] },
  { title: "Les panneaux de travail", rows: [
    ["Ctrl+Entrée", "Créer depuis le composeur, appliquer le stockage, enregistrer les réglages"],
    ["Entrée", "Dans le champ d'une nouvelle zone : la créer"],
    ["Double-clic", "Sur le bord d'un panneau : lui rendre sa taille"],
  ] },
];

export const kbd = (chord) => chord.split("+").map((k) => `<kbd>${escapeHTML(KEYS[k] || k)}</kbd>`).join("");

// A cell may offer two chords; a lone "/" is the key itself, not a choice. A
// run of single characters separated by spaces is a set of keys, each its own.
const cell = (keys) => keys.split(" / ").map((c) => (/^\S( \S)+$/.test(c)
  ? c.split(" ").map((s) => `<kbd>${escapeHTML(s)}</kbd>`).join("")
  : kbd(c))).join('<span class="sep">/</span>');

function render() {
  el.body.innerHTML = GROUPS.map((g) => `
    <section class="shortcuts-group">
      <h3>${escapeHTML(g.title)}</h3>
      <dl>${g.rows.map(([k, what]) =>
        `<div><dt>${cell(k)}</dt><dd>${escapeHTML(what)}</dd></div>`).join("")}</dl>
    </section>`).join("");
}

export function isShortcutsOpen() {
  return !el.panel.hidden;
}

export function openShortcuts() {
  render();
  el.panel.hidden = false;
  el.panel.focus();
}

export function closeShortcuts() {
  el.panel.hidden = true;
}

export function toggleShortcuts() {
  if (isShortcutsOpen()) closeShortcuts();
  else openShortcuts();
}

// Modal, like the palette: the scrim closes it, and so does Escape — in the
// capture phase, because the global handler would otherwise unwind a layer of
// the flow behind a list the person is only reading.
el.panel.addEventListener("click", (e) => {
  if (e.target === el.panel) closeShortcuts();
});
window.addEventListener("keydown", (e) => {
  if (!isShortcutsOpen() || e.key !== "Escape") return;
  e.preventDefault();
  e.stopImmediatePropagation();
  closeShortcuts();
}, true);
