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
const KEYS = MAC ? { Ctrl: "⌘", Alt: "⌥", Maj: "⇧" } : { Ctrl: "Ctrl", Alt: "Alt", Maj: "Maj" };

// A chord is written with "+", and a choice between two with " / ".
const GROUPS = [
  { title: "Partout", rows: [
    ["Ctrl+K", "Palette : tout chercher, toute commande"],
    ["/", "La même, d'une main"],
    ["Ctrl+Maj+?", "Cette liste"],
    ["Ctrl+,", "Réglages"],
    ["T", "Thème clair / sombre"],
    ["Échap", "Fermer le dernier panneau ouvert, un par appui, jusqu'à l'accueil"],
    ["Alt+← / Alt+→", "Revenir à la place précédente / suivante : un projet, un objet (aussi les boutons de la souris)"],
  ] },
  { title: "Le flow", rows: [
    ["F", "Ajuster à l'écran"],
    ["C", "Centrer sur l'objet sélectionné"],
    ["← / →", "Sélectionner l'étape en amont / en aval"],
    ["↑ / ↓", "Sélectionner l'objet au-dessus / au-dessous"],
    ["R", "Recharger depuis DSS"],
    ["L", "Cadrer le lineage de l'objet"],
    ["I", "Isoler le lineage"],
    ["Maj+L", "Lineage des colonnes du dataset sélectionné, ou le refermer"],
    ["Maj+clic", "Ajouter ou enlever un objet de la sélection"],
    ["H", "Changements récents"],
    ["A", "Scénarios du projet"],
    ["V", "Variables du projet"],
    ["Q / Ctrl+J", "Console SQL : écrire une requête et l'envoyer à Snowflake"],
  ] },
  { title: "L'objet sélectionné", rows: [
    ["E", "Éditer le code de la recipe"],
    ["S", "Réglages du dataset, ou stockage de la sélection"],
    ["D", "Premières lignes du dataset"],
    ["Maj+Q", "Interroger la table Snowflake du dataset dans la console SQL"],
    ["N / Maj+N", "Nouvelle recipe / nouveau dataset"],
    ["B", "Construire cet objet"],
    ["Maj+B", "Construire ce qui manque en amont"],
    ["Alt+B", "Tout reconstruire en amont (à confirmer)"],
    ["Suppr", "Supprimer (à confirmer)"],
  ] },
  { title: "L'éditeur de code", rows: [
    ["Ctrl+S", "Enregistrer (l'éditeur ne le fait pas tout seul)"],
    ["Ctrl+Entrée", "Exécuter la requête"],
    ["Ctrl+Maj+F", "Formater le SQL"],
    ["Ctrl+Espace", "Proposer une complétion"],
    ["↑ / ↓", "Parcourir les propositions"],
    ["Entrée / Tab", "Prendre la proposition"],
    ["Tab / Maj+Tab", "Indenter / désindenter les lignes touchées"],
    ["Ctrl+Maj+U / L, ou Alt+U / L", "Sélection en majuscules / minuscules"],
    ["Ctrl+Z", "Annuler, une paire de parenthèses d'un coup"],
    ["Échap", "Fermer la complétion, puis l'éditeur"],
  ] },
  { title: "La console SQL", rows: [
    ["Ctrl+Entrée", "Exécuter — la sélection seule s'il y en a une"],
    ["Ctrl+Maj+F", "Formater le SQL"],
    ["Ctrl+Espace", "Proposer une complétion : les tables du projet sur la connexion"],
    ["Échap", "Fermer la complétion, puis quitter le champ"],
    ["Ctrl+J", "Ouvrir ou fermer la console, de n'importe où"],
  ] },
  { title: "La palette", rows: [
    ["> @ ! : # * $", "Commandes, datasets, recipes, colonnes, projets, scénarios, code"],
    ["↑ / ↓", "Parcourir les résultats"],
    ["Entrée", "Ouvrir le résultat choisi"],
    ["Maj+Entrée", "Allumer sur le flow tout ce qui répond"],
  ] },
  { title: "Le composeur", rows: [
    ["Ctrl+Entrée", "Créer, depuis n'importe où dans le composeur"],
  ] },
];

const kbd = (chord) => chord.split("+").map((k) => `<kbd>${escapeHTML(KEYS[k] || k)}</kbd>`).join("");

// A cell may offer two chords; a lone "/" is the key itself, not a choice.
const cell = (keys) => keys.split(" / ").map((c) => (/^[>@!:#*$ ]+$/.test(c)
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
