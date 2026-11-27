# Dépendances patchées

`egui-wgpu/` : egui-wgpu 0.37.0 de crates.io (MIT OR Apache-2.0), branché par
`[patch.crates-io]` dans `Cargo.toml`. Un seul changement, dans
`src/winit.rs` (chercher `dku:`) : la fenêtre qui a le focus n'attend plus le
frame callback de Wayland avant chaque image, la FIFO du swapchain suffit à la
cadence. Mesure et raison dans le commentaire et dans `PLAN-MIGRATION.md`
(4.1bis, cadence). À reporter ou à retirer à chaque montée de version d'egui :
`diff -r vendor/egui-wgpu ~/.cargo/registry/src/*/egui-wgpu-<version>`.
