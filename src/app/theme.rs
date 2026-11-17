//! The two themes, with the colours of the web page's app.css, and the fonts
//! it embeds.

use eframe::egui::{self, Color32, FontData, FontDefinitions, FontFamily};

/// The colours the interface paints with, named as app.css names them.
#[derive(Clone, Copy)]
pub struct Palette {
    pub dark: bool,
    pub bg: Color32,
    pub bg_panel: Color32,
    pub bg_elevated: Color32,
    pub bg_hover: Color32,
    pub bg_active: Color32,
    pub border: Color32,
    pub border_strong: Color32,
    pub text: Color32,
    pub text_dim: Color32,
    pub text_faint: Color32,
    pub accent: Color32,
    pub accent_soft: Color32,
    pub danger: Color32,
    pub node_dataset: Color32,
    pub node_recipe: Color32,
    pub node_folder: Color32,
    pub node_model: Color32,
    pub node_streaming: Color32,
    pub node_unknown: Color32,
    pub card_edge: Color32,
}

const fn rgb(v: u32) -> Color32 {
    Color32::from_rgb((v >> 16) as u8, (v >> 8) as u8, v as u8)
}

const fn white(a: f32) -> Color32 {
    let v = (a * 255.0) as u8;
    Color32::from_rgba_premultiplied(v, v, v, v)
}

const fn black(a: f32) -> Color32 {
    Color32::from_rgba_premultiplied(0, 0, 0, (a * 255.0) as u8)
}

pub const DARK: Palette = Palette {
    dark: true,
    bg: rgb(0x0e0f11),
    bg_panel: rgb(0x1a1b1f),
    bg_elevated: rgb(0x232429),
    bg_hover: rgb(0x2b2c32),
    bg_active: rgb(0x34353c),
    border: white(0.09),
    border_strong: white(0.16),
    text: rgb(0xececef),
    text_dim: rgb(0x9b9fa8),
    text_faint: rgb(0x71757e),
    accent: rgb(0x7262e6),
    accent_soft: Color32::from_rgba_premultiplied(18, 16, 37, 41),
    danger: rgb(0xe5484d),
    node_dataset: rgb(0x5b9bff),
    node_recipe: rgb(0xecb24f),
    node_folder: rgb(0xa48bf0),
    node_model: rgb(0x4cc9a6),
    node_streaming: rgb(0xef7a9a),
    node_unknown: rgb(0x9b9fa8),
    card_edge: white(0.12),
};

pub const LIGHT: Palette = Palette {
    dark: false,
    bg: rgb(0xfafafa),
    bg_panel: rgb(0xffffff),
    bg_elevated: rgb(0xffffff),
    bg_hover: rgb(0xf0f1f4),
    bg_active: rgb(0xe5e7eb),
    border: black(0.09),
    border_strong: black(0.17),
    text: rgb(0x16181d),
    text_dim: rgb(0x5f636b),
    text_faint: rgb(0x70757e),
    accent: rgb(0x5c49c9),
    accent_soft: Color32::from_rgba_premultiplied(9, 7, 20, 26),
    danger: rgb(0xc62b30),
    node_dataset: rgb(0x2563c9),
    node_recipe: rgb(0xb3730f),
    node_folder: rgb(0x6f48c4),
    node_model: rgb(0x157560),
    node_streaming: rgb(0xc23a62),
    node_unknown: rgb(0x6b7078),
    card_edge: black(0.10),
};

impl Palette {
    /// The colour of an object of the flow, by the kind the server names.
    pub fn kind(&self, kind: &str) -> Color32 {
        match kind {
            "dataset" => self.node_dataset,
            "recipe" => self.node_recipe,
            "folder" => self.node_folder,
            "model" => self.node_model,
            "streaming" => self.node_streaming,
            _ => self.node_unknown,
        }
    }

    /// egui's own widgets, in these colours.
    pub fn apply(&self, ctx: &egui::Context) {
        let mut v = if self.dark { egui::Visuals::dark() } else { egui::Visuals::light() };
        v.panel_fill = self.bg;
        v.window_fill = self.bg_elevated;
        v.extreme_bg_color = self.bg_panel;
        v.faint_bg_color = self.bg_hover;
        v.override_text_color = Some(self.text);
        v.hyperlink_color = self.accent;
        v.selection.bg_fill = self.accent_soft;
        v.selection.stroke.color = self.accent;
        v.window_stroke.color = self.border;
        for (w, fill) in [
            (&mut v.widgets.noninteractive, self.bg_panel),
            (&mut v.widgets.inactive, self.bg_elevated),
            (&mut v.widgets.hovered, self.bg_hover),
            (&mut v.widgets.active, self.bg_active),
            (&mut v.widgets.open, self.bg_active),
        ] {
            w.bg_fill = fill;
            w.weak_bg_fill = fill;
            w.bg_stroke.color = self.border;
            w.fg_stroke.color = self.text;
        }
        v.widgets.noninteractive.bg_stroke.color = self.border;
        ctx.set_visuals(v);
    }
}

/// Inter for the interface and JetBrains Mono for names and code, as the page
/// has them. Converted once from the page's woff2 files, which egui cannot
/// read.
pub fn fonts(ctx: &egui::Context) {
    let mut f = FontDefinitions::empty();
    for (name, bytes) in [
        ("Inter", &include_bytes!("fonts/Inter.ttf")[..]),
        ("JetBrainsMono", &include_bytes!("fonts/JetBrainsMono-latin.ttf")[..]),
        ("JetBrainsMono-ext", &include_bytes!("fonts/JetBrainsMono-latin-ext.ttf")[..]),
    ] {
        f.font_data.insert(name.into(), FontData::from_static(bytes).into());
    }
    f.families.insert(FontFamily::Proportional, vec!["Inter".into(), "JetBrainsMono".into(), "JetBrainsMono-ext".into()]);
    f.families.insert(FontFamily::Monospace, vec!["JetBrainsMono".into(), "JetBrainsMono-ext".into(), "Inter".into()]);
    ctx.set_fonts(f);
    ctx.all_styles_mut(|s| {
        use egui::{FontId, TextStyle};
        s.text_styles = [
            (TextStyle::Small, FontId::proportional(12.0)),
            (TextStyle::Body, FontId::proportional(13.0)),
            (TextStyle::Button, FontId::proportional(13.0)),
            (TextStyle::Heading, FontId::proportional(24.0)),
            (TextStyle::Monospace, FontId::monospace(13.0)),
        ]
        .into();
    });
}
