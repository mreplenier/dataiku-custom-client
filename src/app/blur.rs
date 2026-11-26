//! `filter: blur()`, natively. egui has no blur, so a picture to blur is
//! tessellated as egui would draw it, rendered by egui's own renderer into a
//! texture of its own, blurred there in two Gaussian passes (across, then
//! down, `blur(n)` being a deviation of n px), and put back in its layer as
//! one textured rectangle, faded as the page fades the blurred picture.
//!
//! Glyphs laid out for the first time on the frame itself are not in the GPU
//! atlas yet when the picture is rendered, so they are missing from it on that
//! frame. A picture blurs while it comes out of nothing or goes into it, and
//! that first frame is the one where it barely shows.

use std::sync::{Mutex, OnceLock};

use eframe::egui::{self, Color32, Rect, Shape, epaint::{ClippedShape, Mesh}, emath::TSTransform, pos2, vec2};
use eframe::{egui_wgpu, wgpu};

static GPU: OnceLock<Mutex<Gpu>> = OnceLock::new();

const SHADER: &str = r"
struct Params { dir: vec2<i32>, size: vec2<i32>, sigma: f32 };
@group(0) @binding(0) var src: texture_2d<f32>;
@group(0) @binding(1) var<uniform> p: Params;

@vertex fn vs(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
    let at = vec2<f32>(f32((i << 1u) & 2u), f32(i & 2u));
    return vec4<f32>(at * 2.0 - 1.0, 0.0, 1.0);
}

// Premultiplied, in the framebuffer's gamma space as Chrome blurs; what lies
// outside the picture is transparent.
@fragment fn fs(@builtin(position) at: vec4<f32>) -> @location(0) vec4<f32> {
    let c = vec2<i32>(at.xy);
    let r = i32(ceil(p.sigma * 3.0));
    var sum = vec4<f32>(0.0);
    var total = 0.0;
    for (var k = -r; k <= r; k++) {
        let w = exp(-f32(k * k) / (2.0 * p.sigma * p.sigma));
        total += w;
        let q = c + p.dir * k;
        if all(q >= vec2<i32>(0)) && all(q < p.size) {
            sum += w * textureLoad(src, q, 0);
        }
    }
    return sum / total;
}
";

struct Gpu {
    rs: egui_wgpu::RenderState,
    pipeline: wgpu::RenderPipeline,
    layout: wgpu::BindGroupLayout,
    /// Across and down, each pass its parameters.
    params: [wgpu::Buffer; 2],
    /// Where a picture is drawn and blurred across, shared by the pictures of
    /// a frame: each is rendered and blurred in a submission of its own.
    work: Option<Work>,
    /// The blurred pictures, one per picture of the frame, kept until it is
    /// painted.
    outs: Vec<Out>,
    frame: u64,
    used: usize,
}

struct Work {
    size: [u32; 2],
    drawn: wgpu::TextureView,
    /// Drawn, then across: what each pass reads.
    reads: [wgpu::BindGroup; 2],
    across: wgpu::TextureView,
}

struct Out {
    size: [u32; 2],
    view: wgpu::TextureView,
    id: egui::TextureId,
}

/// Readies the blur on the window's GPU; without one, pictures stay sharp.
pub fn install(rs: Option<&egui_wgpu::RenderState>) {
    let Some(rs) = rs else { return };
    let d = &rs.device;
    let module = d.create_shader_module(wgpu::ShaderModuleDescriptor { label: Some("blur"), source: wgpu::ShaderSource::Wgsl(SHADER.into()) });
    let entry = |binding, ty| wgpu::BindGroupLayoutEntry { binding, visibility: wgpu::ShaderStages::FRAGMENT, ty, count: None };
    let layout = d.create_bind_group_layout(&wgpu::BindGroupLayoutDescriptor {
        label: Some("blur"),
        entries: &[
            entry(0, wgpu::BindingType::Texture { multisampled: false, sample_type: wgpu::TextureSampleType::Float { filterable: false }, view_dimension: wgpu::TextureViewDimension::D2 }),
            entry(1, wgpu::BindingType::Buffer { ty: wgpu::BufferBindingType::Uniform, has_dynamic_offset: false, min_binding_size: None }),
        ],
    });
    let pipeline_layout = d.create_pipeline_layout(&wgpu::PipelineLayoutDescriptor { label: Some("blur"), bind_group_layouts: &[Some(&layout)], immediate_size: 0 });
    let pipeline = d.create_render_pipeline(&wgpu::RenderPipelineDescriptor {
        label: Some("blur"),
        layout: Some(&pipeline_layout),
        vertex: wgpu::VertexState { module: &module, entry_point: Some("vs"), buffers: &[], compilation_options: Default::default() },
        primitive: Default::default(),
        depth_stencil: None,
        multisample: Default::default(),
        fragment: Some(wgpu::FragmentState {
            module: &module,
            entry_point: Some("fs"),
            targets: &[Some(wgpu::ColorTargetState { format: wgpu::TextureFormat::Rgba8Unorm, blend: None, write_mask: wgpu::ColorWrites::ALL })],
            compilation_options: Default::default(),
        }),
        multiview_mask: None,
        cache: None,
    });
    let param = || d.create_buffer(&wgpu::BufferDescriptor { label: Some("blur"), size: 32, usage: wgpu::BufferUsages::UNIFORM | wgpu::BufferUsages::COPY_DST, mapped_at_creation: false });
    let params = [param(), param()];
    let _ = GPU.set(Mutex::new(Gpu { rs: rs.clone(), pipeline, layout, params, work: None, outs: Vec::new(), frame: u64::MAX, used: 0 }));
}

pub fn ready() -> bool {
    GPU.get().is_some()
}

/// `shapes` as one picture blurred by `sigma` points and painted at
/// `opacity`, cut to `clip`; None when none of it shows.
pub fn picture(ctx: &egui::Context, mut shapes: Vec<ClippedShape>, sigma: f32, opacity: f32, clip: Rect) -> Option<ClippedShape> {
    let mut gpu = GPU.get()?.lock().unwrap_or_else(|e| e.into_inner());
    let ppp = ctx.pixels_per_point();
    let seen = shapes.iter().map(|c| (c.transform_after_tessellation * c.shape.visual_bounding_rect()).intersect(c.clip_rect)).filter(|r| r.is_positive()).fold(Rect::NOTHING, |a, r| a.union(r));
    let bounds = seen.expand(sigma * 3.0).intersect(clip).intersect(ctx.content_rect());
    if !bounds.is_positive() {
        return None;
    }
    let (x0, y0) = ((bounds.min.x * ppp).floor(), (bounds.min.y * ppp).floor());
    let size = [((bounds.max.x * ppp).ceil() - x0) as u32, ((bounds.max.y * ppp).ceil() - y0) as u32];
    // Drawn from the picture's corner, on whole pixels.
    let origin = pos2(x0, y0) / ppp;
    let to = TSTransform::from_translation(-origin.to_vec2());
    for c in &mut shapes {
        c.transform(to);
    }
    let prims = ctx.tessellate(shapes, ppp);

    let frame = ctx.cumulative_frame_nr();
    if gpu.frame != frame {
        (gpu.frame, gpu.used) = (frame, 0);
    }
    gpu.fit(size);
    let slot = gpu.used;
    gpu.used += 1;
    let out = gpu.out(slot, size);
    let g = &*gpu;
    let work = g.work.as_ref()?;
    let (d, q) = (&g.rs.device, &g.rs.queue);
    let mut renderer = g.rs.renderer.write();
    let mut enc = d.create_command_encoder(&Default::default());
    let screen = egui_wgpu::ScreenDescriptor { size_in_pixels: size, pixels_per_point: ppp };
    let mut cmds = renderer.update_buffers(d, q, &mut enc, &prims, &screen);
    {
        let mut pass = begin(&mut enc, &work.drawn).forget_lifetime();
        renderer.render(&mut pass, &prims, &screen);
    }
    let s = sigma * ppp;
    for (i, (dir, target)) in [([1, 0], &work.across), ([0, 1], &g.outs[out].view)].into_iter().enumerate() {
        let mut bytes = Vec::with_capacity(32);
        for v in [dir[0], dir[1], size[0] as i32, size[1] as i32] {
            bytes.extend_from_slice(&v.to_ne_bytes());
        }
        bytes.extend_from_slice(&[s, 0.0, 0.0, 0.0].map(f32::to_ne_bytes).concat());
        q.write_buffer(&g.params[i], 0, &bytes);
        let mut pass = begin(&mut enc, target);
        pass.set_viewport(0.0, 0.0, size[0] as f32, size[1] as f32, 0.0, 1.0);
        pass.set_scissor_rect(0, 0, size[0], size[1]);
        pass.set_pipeline(&g.pipeline);
        pass.set_bind_group(0, &work.reads[i], &[]);
        pass.draw(0..3, 0..1);
    }
    cmds.push(enc.finish());
    q.submit(cmds);

    let full = g.outs[out].size;
    let mut mesh = Mesh::with_texture(g.outs[out].id);
    let uv = Rect::from_min_max(pos2(0.0, 0.0), pos2(size[0] as f32 / full[0] as f32, size[1] as f32 / full[1] as f32));
    mesh.add_rect_with_uv(Rect::from_min_size(origin, vec2(size[0] as f32, size[1] as f32) / ppp), uv, Color32::WHITE.gamma_multiply(opacity));
    Some(ClippedShape::new(clip, Shape::mesh(mesh)))
}

/// Lets the textures go once a frame has passed without a blur.
pub fn idle(ctx: &egui::Context) {
    let Some(gpu) = GPU.get() else { return };
    let mut gpu = gpu.lock().unwrap_or_else(|e| e.into_inner());
    if gpu.frame == ctx.cumulative_frame_nr() || (gpu.work.is_none() && gpu.outs.is_empty()) {
        return;
    }
    let outs = std::mem::take(&mut gpu.outs);
    let mut renderer = gpu.rs.renderer.write();
    for o in &outs {
        renderer.free_texture(&o.id);
    }
    drop(renderer);
    gpu.work = None;
}

/// A pass over `view`, cleared to nothing.
fn begin<'a>(enc: &'a mut wgpu::CommandEncoder, view: &'a wgpu::TextureView) -> wgpu::RenderPass<'a> {
    enc.begin_render_pass(&wgpu::RenderPassDescriptor {
        label: Some("blur"),
        color_attachments: &[Some(wgpu::RenderPassColorAttachment { view, depth_slice: None, resolve_target: None, ops: wgpu::Operations { load: wgpu::LoadOp::Clear(wgpu::Color::TRANSPARENT), store: wgpu::StoreOp::Store } })],
        ..Default::default()
    })
}

/// Grown in steps, so that a box that changes size every frame does not
/// make new textures every frame.
fn grown(have: [u32; 2], need: [u32; 2]) -> Option<[u32; 2]> {
    (need[0] > have[0] || need[1] > have[1]).then(|| [have[0].max(need[0].next_multiple_of(256)), have[1].max(need[1].next_multiple_of(256))])
}

impl Gpu {
    fn texture(&self, size: [u32; 2], format: wgpu::TextureFormat) -> wgpu::Texture {
        let read = format.remove_srgb_suffix();
        self.rs.device.create_texture(&wgpu::TextureDescriptor {
            label: Some("blur"),
            size: wgpu::Extent3d { width: size[0], height: size[1], depth_or_array_layers: 1 },
            mip_level_count: 1,
            sample_count: 1,
            dimension: wgpu::TextureDimension::D2,
            format,
            usage: wgpu::TextureUsages::RENDER_ATTACHMENT | wgpu::TextureUsages::TEXTURE_BINDING,
            view_formats: if read == format { &[] } else { std::slice::from_ref(&read) },
        })
    }

    fn fit(&mut self, need: [u32; 2]) {
        let have = self.work.as_ref().map_or([0, 0], |w| w.size);
        let Some(size) = grown(have, need) else { return };
        // egui draws into the framebuffer's format; the pass reads it as
        // stored, in gamma space.
        let format = self.rs.target_format;
        let drawn = self.texture(size, format);
        let read = drawn.create_view(&wgpu::TextureViewDescriptor { format: Some(format.remove_srgb_suffix()), ..Default::default() });
        let across = self.texture(size, wgpu::TextureFormat::Rgba8Unorm).create_view(&Default::default());
        let group = |view: &wgpu::TextureView, params: &wgpu::Buffer| {
            self.rs.device.create_bind_group(&wgpu::BindGroupDescriptor {
                label: Some("blur"),
                layout: &self.layout,
                entries: &[wgpu::BindGroupEntry { binding: 0, resource: wgpu::BindingResource::TextureView(view) }, wgpu::BindGroupEntry { binding: 1, resource: params.as_entire_binding() }],
            })
        };
        let reads = [group(&read, &self.params[0]), group(&across, &self.params[1])];
        self.work = Some(Work { size, drawn: drawn.create_view(&Default::default()), reads, across });
    }

    /// The picture's texture in `slot`, at least `need` large.
    fn out(&mut self, slot: usize, need: [u32; 2]) -> usize {
        let have = self.outs.get(slot).map_or([0, 0], |o| o.size);
        if let Some(size) = grown(have, need) {
            let view = self.texture(size, wgpu::TextureFormat::Rgba8Unorm).create_view(&Default::default());
            let mut renderer = self.rs.renderer.write();
            if let Some(o) = self.outs.get_mut(slot) {
                renderer.update_egui_texture_from_wgpu_texture(&self.rs.device, &view, wgpu::FilterMode::Linear, o.id);
                (o.size, o.view) = (size, view);
            } else {
                let id = renderer.register_native_texture(&self.rs.device, &view, wgpu::FilterMode::Linear);
                self.outs.push(Out { size, view, id });
            }
        }
        slot
    }
}
