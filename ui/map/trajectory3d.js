/* Altitude-aware trajectories and vertical guides in MapLibre Mercator space. */
export function createTrajectory3DLayer({ id = "trajectory-altitude-3d" } = {}) {
  let vertices = new Float32Array();
  let dirty = true;
  let visible = true;
  let map;
  let program;
  let buffer;
  let attributes;
  let uniforms;
  const corners = [[0, -1], [1, -1], [1, 1], [0, -1], [1, 1], [0, 1]];
  const fallback = [0.05, 0.58, 0.52, 1];
  const layer = {
    id,
    type: "custom",
    renderingMode: "3d",
    setVisible(value) { visible = value; map?.triggerRepaint(); },
    setTrajectories(trajectories) {
      const data = [];
      const add = (start, end, color, width) => {
        for (const corner of corners) data.push(...start, ...end, ...corner, ...color, width);
      };
      for (const trajectory of trajectories) {
        for (const stage of trajectory.stages || []) {
          const points = (stage.trajectory || []).filter(p =>
            [p.lng, p.lat, p.altitude_m].every(v => Number.isFinite(Number(v))));
          const elevated = points.map(p => {
            const m = maplibregl.MercatorCoordinate.fromLngLat([Number(p.lng), Number(p.lat)], Math.max(0, Number(p.altitude_m)));
            return [m.x, m.y, m.z];
          });
          const color = /^#[0-9a-f]{6}$/i.test(stage.color||'') ? [1,3,5].map(i=>parseInt(stage.color.slice(i,i+2),16)/255).concat(1) : fallback;
          for (let i = 1; i < elevated.length; i++) add(elevated[i - 1], elevated[i], color, 3);
          const interval = Math.max(1, Math.ceil(points.length / 10));
          elevated.forEach((point, i) => {
            if (i % interval === 0 || i === elevated.length - 1) {
              add([point[0], point[1], 0], point, [...color.slice(0, 3), 0.55], 1.2);
            }
          });
        }
      }
      vertices = new Float32Array(data);
      dirty = true;
      map?.triggerRepaint();
    },
    onAdd(instance, gl) {
      map = instance;
      const compile = (type, source) => {
        const shader = gl.createShader(type);
        gl.shaderSource(shader, source);
        gl.compileShader(shader);
        if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(shader));
        return shader;
      };
      const vertex = compile(gl.VERTEX_SHADER, `
        precision highp float;
        attribute vec3 a_start;
        attribute vec3 a_end;
        attribute vec2 a_corner;
        attribute vec4 a_color;
        attribute float a_width;
        uniform mat4 u_matrix;
        uniform vec2 u_viewport;
        varying vec4 v_color;
        void main() {
          vec4 start = u_matrix * vec4(a_start, 1.0);
          vec4 end = u_matrix * vec4(a_end, 1.0);
          vec2 delta = (end.xy / end.w - start.xy / start.w) * u_viewport;
          vec2 normal = vec2(-delta.y, delta.x) / max(length(delta), 0.00001);
          gl_Position = mix(start, end, a_corner.x);
          gl_Position.xy += normal * a_corner.y * a_width / u_viewport * gl_Position.w;
          v_color = a_color;
        }
      `);
      const fragment = compile(gl.FRAGMENT_SHADER, `
        precision mediump float;
        varying vec4 v_color;
        void main() { gl_FragColor = vec4(v_color.rgb * v_color.a, v_color.a); }
      `);
      program = gl.createProgram();
      gl.attachShader(program, vertex);
      gl.attachShader(program, fragment);
      gl.linkProgram(program);
      gl.deleteShader(vertex);
      gl.deleteShader(fragment);
      if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(program));
      buffer = gl.createBuffer();
      attributes = ["a_start", "a_end", "a_corner", "a_color", "a_width"].map(name => gl.getAttribLocation(program, name));
      uniforms = ["u_matrix", "u_viewport"].map(name => gl.getUniformLocation(program, name));
      dirty = true;
    },
    render(gl, args) {
      if (!visible || !vertices.length) return;
      gl.useProgram(program);
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
      if (dirty) { gl.bufferData(gl.ARRAY_BUFFER, vertices, gl.STATIC_DRAW); dirty = false; }
      let offset = 0;
      [3, 3, 2, 4, 1].forEach((size, i) => {
        gl.enableVertexAttribArray(attributes[i]);
        gl.vertexAttribPointer(attributes[i], size, gl.FLOAT, false, 13 * 4, offset * 4);
        offset += size;
      });
      gl.uniformMatrix4fv(uniforms[0], false, args.defaultProjectionData.mainMatrix);
      gl.uniform2f(uniforms[1], gl.drawingBufferWidth, gl.drawingBufferHeight);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      gl.depthMask(false);
      gl.drawArrays(gl.TRIANGLES, 0, vertices.length / 13);
      for (const attribute of attributes) gl.disableVertexAttribArray(attribute);
    },
    onRemove(_map, gl) { gl.deleteBuffer(buffer); gl.deleteProgram(program); },
  };
  return layer;
}
