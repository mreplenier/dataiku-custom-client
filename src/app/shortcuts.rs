//! The list of every shortcut, as shortcuts.js and app.css's `.shortcuts`
//! have it: a modal over the window, opened by the dock's « ? », the palette
//! and Ctrl+Maj+?. Static on purpose: a shortcut is a fact about the key
//! handlers, not about the instance.

use eframe::egui::{self, Align2, Rect, Sense, Stroke, pos2, vec2};

use super::kit;
use super::motion::{self, Look};
use super::theme::{Palette, sans};

/// `GROUPS`: a chord is written with "+", a choice between two with " / ".
const GROUPS: &[(&str, &[(&str, &str)])] = &[
    ("Partout", &[
        ("Ctrl+K", "Palette : tout chercher, toute commande"),
        ("/", "La même, d'une main"),
        ("Ctrl+Maj+?", "Cette liste"),
        ("Ctrl+,", "Réglages"),
        ("T", "Thème clair / sombre"),
        ("Échap", "Fermer le dernier panneau ouvert, un par appui, jusqu'à l'accueil"),
        ("Alt+U / Alt+L", "Dans tout champ où l'on écrit : la sélection en majuscules / minuscules (aussi Ctrl+Maj+U / L, hors Linux)"),
        ("Alt+← / Alt+→", "Revenir à la place précédente / suivante : un projet, un objet (aussi les boutons de la souris)"),
    ]),
    ("L'accueil", &[
        ("↑ / ↓", "Parcourir les projets"),
        ("Entrée", "Ouvrir le projet choisi"),
        ("Échap", "Vider la recherche"),
    ]),
    ("Le flow", &[
        ("F", "Ajuster à l'écran"),
        ("C", "Centrer sur l'objet sélectionné"),
        ("← / →", "Sélectionner l'étape en amont / en aval ; sur une zone, la zone qui l'alimente / qu'elle alimente"),
        ("↑ / ↓", "Sélectionner l'objet, ou la zone, au-dessus / au-dessous"),
        ("R", "Recharger depuis DSS"),
        ("L", "Cadrer le lineage de l'objet"),
        ("I", "Isoler le lineage, ou en sortir"),
        ("Maj+L", "Lineage des colonnes du dataset sélectionné — d'une recipe : celui qu'elle écrit —, ou le refermer"),
        ("H", "Changements récents"),
        ("A", "Scénarios du projet"),
        ("V", "Variables du projet"),
        ("Q", "Console SQL : écrire une requête et l'envoyer à Snowflake"),
    ]),
    ("À la souris, sur le flow", &[
        ("Molette", "Zoomer autour du pointeur"),
        ("Maj+clic", "Ajouter ou enlever un objet, ou une zone, de la sélection"),
        ("Maj+glisser", "Sélectionner tout ce que le cadre touche"),
        ("Double-clic", "Centrer sur l'objet, ouvrir la zone sur la carte, ajuster si c'est le fond ; sur le nom d'une bande, le renommer"),
        ("Clic droit", "Le menu de l'objet ou de la zone"),
    ]),
    ("Le lineage des colonnes", &[
        ("F", "Ajuster les tables à l'écran"),
        ("Maj+L / Échap", "Revenir au flow"),
    ]),
    ("L'objet sélectionné", &[
        ("E", "Éditer le code de la recipe"),
        ("Maj+E", "Ouvrir la recipe à côté de l'éditeur, en lecture seule, pour la comparer ou en copier un bout ; elle y reste quand l'éditeur change de recipe"),
        ("F2", "Renommer la recipe ou le dataset (aussi un clic sur son nom en haut du panneau)"),
        ("S", "Réglages de la recipe ou du dataset, ou stockage de la sélection"),
        ("D", "Premières lignes du dataset"),
        ("Maj+Q", "Interroger la table Snowflake du dataset dans la console SQL"),
        ("N / Maj+N", "Nouvelle recipe / nouveau dataset"),
        ("B", "Construire cet objet"),
        ("Maj+B", "Construire ce qui manque en amont"),
        ("Alt+B", "Tout reconstruire en amont (à confirmer)"),
        ("Suppr / Retour", "Supprimer l'objet ou la sélection (à confirmer)"),
    ]),
    ("Les lignes d'un dataset", &[
        ("Clic", "Sur le numéro d'une ligne : la voir en fiche"),
        ("↑ / ↓", "Ligne précédente / suivante dans la fiche (aussi K / J)"),
        ("Échap", "Fermer la fiche, le filtre ou la comparaison, puis le panneau"),
    ]),
    ("Les champs de code", &[
        ("Tab / Maj+Tab", "Indenter / désindenter les lignes touchées"),
        ("Entrée", "Garder l'indentation ; après une parenthèse, ouvrir un bloc ; devant la fermante, la ramener au niveau de son ouvrante"),
        ("Ctrl+← / →", "Mot précédent / suivant (a.col_name : trois arrêts) ; avec Maj, étendre la sélection"),
        ("Ctrl+Retour / Suppr", "Effacer jusqu'au début / à la fin du mot"),
        ("( [ { ' \"", "Fermer la paire, ou entourer la sélection"),
        ("Retour", "Entre une paire vide, effacer les deux"),
        ("Ctrl+Z", "Annuler, une paire de parenthèses d'un coup"),
        ("Ctrl+Maj+Z / Ctrl+Y", "Rétablir"),
        ("Ctrl+F / Ctrl+H", "Rechercher / remplacer (éditeur de recipe, console) ; la recipe lue à côté se cherche, sans remplacer"),
        ("Entrée / Maj+Entrée", "Dans la recherche : résultat suivant / précédent (aussi F3 / Maj+F3)"),
        ("Alt+C / W / R", "Dans la recherche : casse, mot entier, expression régulière"),
        ("Ctrl+Alt+Entrée", "Dans la recherche : tout remplacer"),
    ]),
    ("Plusieurs curseurs", &[
        ("Alt+clic", "Ajouter un curseur, ou retirer celui du clic (éditeur de recipe, console)"),
        ("Alt+Maj+↑ / ↓", "Ajouter un curseur sur la ligne au-dessus / au-dessous (aussi Ctrl+Alt+↑ / ↓, hors GNOME)"),
        ("Alt+Maj+glisser", "Tracer une colonne de curseurs"),
        ("Ctrl+D", "Sélectionner le mot, puis chacune de ses occurrences suivantes"),
        ("Alt+Entrée", "Dans la recherche : un curseur sur chaque résultat"),
        ("Échap", "Revenir à un seul curseur ; saisie, effacement, collage et déplacements valent pour tous, un Ctrl+Z les annule d'un coup"),
    ]),
    ("L'éditeur de recipe", &[
        ("Ctrl+S", "Enregistrer (l'éditeur ne le fait pas tout seul)"),
        ("Ctrl+Entrée", "Exécuter la requête"),
        ("Ctrl+Maj+F", "Formater le SQL"),
        ("Ctrl+Espace", "Proposer une complétion"),
        ("↑ / ↓", "Parcourir les propositions"),
        ("Entrée / Tab", "Prendre la proposition"),
        ("Échap", "Fermer la complétion, la carte du linter, puis l'éditeur"),
    ]),
    ("La console SQL", &[
        ("Ctrl+Entrée", "Exécuter — la sélection seule s'il y en a une"),
        ("Ctrl+Maj+F", "Formater le SQL"),
        ("Ctrl+Espace", "Proposer une complétion : les tables du projet sur la connexion"),
        ("Échap", "Fermer la complétion, l'historique, le résultat, puis la console"),
        ("Ctrl+J", "Ouvrir ou fermer la console, de n'importe où"),
    ]),
    ("Scénarios et variables", &[
        ("Ctrl+S", "Enregistrer le code d'une étape, ou les variables"),
        ("Tab", "Indenter"),
    ]),
    ("La palette", &[
        ("> @ ! : # * $", "Commandes, datasets, recipes, colonnes, projets, scénarios, code"),
        ("Tab / Maj+Tab", "Passer au type de résultat suivant / précédent"),
        ("↑ / ↓", "Parcourir les résultats"),
        ("Entrée", "Ouvrir le résultat choisi"),
        ("Maj+Entrée", "Allumer sur le flow tout ce qui répond"),
    ]),
    ("Les panneaux de travail", &[
        ("Ctrl+Entrée", "Créer depuis le composeur, appliquer le stockage, enregistrer les réglages"),
        ("Entrée", "Dans le champ d'une nouvelle zone : la créer"),
        ("Double-clic", "Sur le bord d'un panneau : lui rendre sa taille"),
    ]),
];

/// `KEYS`: "Ctrl" is the key a Mac does not have, ⌘ stands in for it there,
/// and Alt is the Option key.
pub(crate) fn key(k: &str) -> &str {
    match k {
        "Ctrl" if cfg!(target_os = "macos") => "⌘",
        "Alt" if cfg!(target_os = "macos") => "⌥",
        "Maj" if cfg!(target_os = "macos") => "⇧",
        "Retour" if cfg!(target_os = "macos") => "⌫",
        k => k,
    }
}

/// `cell`: the keys of a row, `None` between two chords (the `.sep`). A
/// lone "/" is the key itself; a run of single characters separated by
/// spaces is a set of keys, each its own.
fn cell(keys: &str) -> Vec<Option<&str>> {
    let mut out = vec![];
    for (i, chord) in keys.split(" / ").enumerate() {
        if i > 0 {
            out.push(None);
        }
        let set = chord.len() > 1 && chord.split(' ').all(|s| s.chars().count() == 1);
        if set {
            out.extend(chord.split(' ').map(Some));
        } else {
            out.extend(chord.split('+').map(|k| Some(key(k))));
        }
    }
    out
}

/// `--fs-sm` at the body's 1.45, and the `dt`'s 176 px.
const LINE: f32 = 13.0 * 1.45;
const DT: f32 = 176.0;

#[derive(Default)]
pub struct Shortcuts {
    pub open: bool,
    /// When it opened: the scrim fades in, the box rises.
    since: f64,
    scroll: f32,
}

impl Shortcuts {
    /// `toggleShortcuts`.
    pub fn toggle(&mut self, now: f64) {
        self.open = !self.open;
        self.since = now;
        self.scroll = 0.0;
    }

    /// Draws the list over `full`; answers a press of « Visite guidée ».
    pub fn ui(&mut self, ui: &mut egui::Ui, p: &Palette, full: Rect) -> bool {
        if !self.open {
            return false;
        }
        let now = ui.input(|i| i.time);
        let layer = egui::LayerId::new(egui::Order::Foreground, ui.scope_id().with("shortcuts"));
        let mut painter = ui.ctx().layer_painter(layer);
        // `.palette`: the scrim fading in over --dur; `.palette-inner`'s
        // `rise` over --dur-morph, out of its blur.
        painter.rect_filled(full, 0.0, kit::scrim(p).gamma_multiply(kit::progress(ui, now, self.since, 0.0, kit::DUR, kit::ease)));
        let rise = kit::progress(ui, now, self.since, 0.0, kit::DUR_MORPH, kit::ease_morph);
        let pic = motion::painted(ui.ctx(), layer, Look { opacity: rise, blur: motion::into(rise), ..motion::STILL }, full);
        painter.multiply_opacity(pic.fade());

        // `.shortcuts-body`: `columns: 2 300px`, 28 apart, in 6 16 16.
        let w = 900f32.min(full.width() - 32.0);
        let inner_w = w - 2.0 - 32.0;
        let cols = if inner_w >= 2.0 * 300.0 + 28.0 { 2 } else { 1 };
        let col_w = (inner_w - 28.0 * (cols - 1) as f32) / cols as f32;
        let dd_font = sans(13.0, 400);
        let kbd_font = sans(12.0, 400);
        let tw = |t: &str, f: &egui::FontId| painter.layout_no_wrap(t.to_string(), f.clone(), p.text).size().x;
        let dd_job = |text: &str, color| {
            let mut job = egui::text::LayoutJob::single_section(kit::unbreakable(text), egui::TextFormat { font_id: dd_font.clone(), color, line_height: Some(LINE), extra_letter_spacing: kit::TRACK, ..Default::default() });
            job.wrap.max_width = col_w - DT - 12.0;
            job
        };
        // Each key's box, laid in the `dt`: 18 high, 3 apart, wrapping at 176.
        let lay_keys = |keys: &'static str| {
            let mut at = vec![];
            let (mut x, mut y) = (0.0f32, 0.0f32);
            for k in cell(keys) {
                let kw = match k {
                    Some(k) => (5.0 + tw(k, &kbd_font) + 5.0 + 2.0).max(18.0),
                    None => 2.0 + tw("/", &kbd_font) + 2.0,
                };
                if x > 0.0 && x + kw > DT {
                    x = 0.0;
                    y += 18.0 + 3.0;
                }
                at.push((k, x, y, kw));
                x += kw + 3.0;
            }
            (at, y + 18.0)
        };
        // A group's height: 12 above, its title and 6 under it, its rows
        // 4 above and below.
        let rows: Vec<Vec<_>> = GROUPS
            .iter()
            .map(|(_, rows)| {
                rows.iter()
                    .map(|(keys, what)| {
                        let (at, kh) = lay_keys(keys);
                        let g = painter.layout_job(dd_job(what, p.text_dim));
                        // `align-items: baseline`: the key's text sits a hair lower.
                        // Lines of 18.85: the galley's own height is rounded to pixels.
                        let h = (g.rows.len() as f32 * LINE).max(0.8 + kh);
                        (at, g, h)
                    })
                    .collect()
            })
            .collect();
        let group_h: Vec<f32> = rows.iter().map(|r| 12.0 + 12.0 * 1.45 + 6.0 + r.iter().map(|x| x.2 + 8.0).sum::<f32>()).collect();
        // `column-fill: balance`: groups in order, cut where the taller
        // column is the shortest.
        let total: f32 = group_h.iter().sum();
        let split = if cols == 1 {
            GROUPS.len()
        } else {
            (0..=GROUPS.len())
                .min_by(|&a, &b| {
                    let h = |k: usize| group_h[..k].iter().sum::<f32>().max(total - group_h[..k].iter().sum::<f32>());
                    h(a).total_cmp(&h(b))
                })
                .unwrap()
        };
        let body_h = group_h[..split].iter().sum::<f32>().max(group_h[split..].iter().sum());
        let head_h = 9.0 + 23.0 + 9.0 + 1.0;
        let h = (1.0 + head_h + 6.0 + body_h + 16.0 + 1.0).min(full.height() * 0.76);
        let top = full.top() + full.height() * 0.14 - 10.0 * (1.0 - rise);
        let inner = Rect::from_min_size(pos2(full.center().x - w / 2.0, top), vec2(w, h));

        // Modal: the scrim closes it, the box keeps its clicks.
        let bg = ui.interact(full, ui.scope_id().with("shortcuts-scrim"), Sense::click());
        if bg.clicked() && !inner.contains(bg.interact_pointer_pos().unwrap_or_default()) {
            self.open = false;
        }
        let _ = ui.interact(inner, ui.scope_id().with("shortcuts-box"), Sense::click());
        kit::lift_lg(&painter, p, inner);
        painter.rect(inner, kit::RADIUS_LG, p.bg_elevated, Stroke::new(1.0, p.border_strong), egui::StrokeKind::Inside);

        // `.shortcuts-head`: the title, and « Visite guidée » in the corner.
        let head = Rect::from_min_size(inner.min + vec2(1.0, 1.0), vec2(w - 2.0, head_h - 1.0));
        painter.hline(inner.x_range(), head.bottom() + 0.5, Stroke::new(1.0, p.border));
        painter.text(pos2(head.left() + 16.0, head.center().y), Align2::LEFT_CENTER, "Raccourcis clavier", sans(13.0, 500), p.text);
        let mut child = ui.new_child(egui::UiBuilder::new().layer_id(layer).max_rect(inner));
        child.multiply_opacity(rise);
        let bw = kit::tiny_width(&painter, p, "Visite guidée");
        let br = Rect::from_min_size(pos2(head.right() - 12.0 - bw, head.top() + 9.0), vec2(bw, 23.0));
        painter.rect_stroke(br, kit::RADIUS_SM, Stroke::new(1.0, p.border_strong), egui::StrokeKind::Inside);
        let tour = kit::tiny(&mut child, &painter, p, br, ui.scope_id().with("shortcuts-tour"), "Visite guidée", false);

        // The body scrolls on its own under the head.
        let body = Rect::from_min_max(pos2(inner.left() + 1.0, head.bottom() + 1.0), pos2(inner.right() - 1.0, inner.bottom() - 1.0));
        let room = (6.0 + body_h + 16.0 - body.height()).max(0.0);
        if child.rect_contains_pointer(body) {
            self.scroll = (self.scroll - ui.input(|i| i.smooth_scroll_delta.y)).clamp(0.0, room);
        }
        if self.scroll > room {
            self.scroll = room;
        }
        let bp = painter.with_clip_rect(body);
        let mut y = body.top() + 6.0 - self.scroll;
        let mut x = body.left() + 16.0;
        let top_y = y;
        for (g, ((title, _), rows)) in GROUPS.iter().zip(rows).enumerate() {
            if g == split {
                x += col_w + 28.0;
                y = top_y;
            }
            // `h3`: 12 px, upper case, 0.04 em apart, faint.
            y += 12.0;
            let job = egui::text::LayoutJob::single_section(title.to_uppercase(), egui::TextFormat { font_id: sans(12.0, 500), color: p.text_faint, extra_letter_spacing: 0.04 * 12.0, ..Default::default() });
            let tg = bp.layout_job(job);
            bp.galley(pos2(x, y + (12.0 * 1.45 - tg.size().y) / 2.0), tg, p.text_faint);
            y += 12.0 * 1.45 + 6.0;
            for (keys, g, h) in rows {
                y += 4.0;
                for (k, kx, ky, kw) in keys {
                    let r = Rect::from_min_size(pos2(x + kx, y + 0.8 + ky), vec2(kw, 18.0));
                    match k {
                        // `kbd`: bordered, on --bg-panel, 3 px round.
                        Some(k) => {
                            bp.rect(r, 3.0, p.bg_panel, Stroke::new(1.0, p.border), egui::StrokeKind::Inside);
                            bp.text(r.center(), Align2::CENTER_CENTER, k, kbd_font.clone(), p.text_dim);
                        }
                        None => {
                            bp.text(r.center(), Align2::CENTER_CENTER, "/", kbd_font.clone(), p.text_faint);
                        }
                    }
                }
                bp.galley(pos2(x + DT + 12.0, y), g, p.text_dim);
                y += h + 4.0;
            }
        }
        pic.end(ui.ctx());
        tour
    }
}
