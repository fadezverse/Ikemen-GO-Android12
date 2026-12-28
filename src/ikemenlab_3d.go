package main

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"

	mgl "github.com/go-gl/mathgl/mgl32"
	lua "github.com/yuin/gopher-lua"
)

// IkemenLab 3D Lobby & ArenaFree Android Engine Bindings
// Provides: modelNew, bgCamera, bgProject, animSetDepth, terrainNew, terrainAt,
//           ikKeysPressed, ikJoystickPressed, arenaFreeVersion, setArenaMode, arenaInfo.

type TerrainMap struct {
	originX float32
	originZ float32
	cell    float32
	nx      int
	nz      int
	heights []float32
}

type brawlSidecar struct {
	Heightmap struct {
		File    string  `json:"file"`
		Cell    float32 `json:"cell"`
		OriginX float32 `json:"originX"`
		OriginZ float32 `json:"originZ"`
		NX      int     `json:"nx"`
		NZ      int     `json:"nz"`
	} `json:"heightmap"`
}

func loadTerrainMap(jsonPath string) (*TerrainMap, error) {
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		return nil, err
	}
	var cfg brawlSidecar
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	hmPath := cfg.Heightmap.File
	if !filepath.IsAbs(hmPath) {
		hmPath = filepath.Join(filepath.Dir(jsonPath), hmPath)
	}
	hBytes, err := os.ReadFile(hmPath)
	if err != nil {
		return nil, err
	}
	count := cfg.Heightmap.NX * cfg.Heightmap.NZ
	if count <= 0 || len(hBytes) < count*4 {
		return nil, os.ErrInvalid
	}
	heights := make([]float32, count)
	for i := 0; i < count; i++ {
		bits := binary.LittleEndian.Uint32(hBytes[i*4 : i*4+4])
		heights[i] = math.Float32frombits(bits)
	}
	return &TerrainMap{
		originX: cfg.Heightmap.OriginX,
		originZ: cfg.Heightmap.OriginZ,
		cell:    cfg.Heightmap.Cell,
		nx:      cfg.Heightmap.NX,
		nz:      cfg.Heightmap.NZ,
		heights: heights,
	}, nil
}

func (t *TerrainMap) heightAt(x, z float32) (float32, bool) {
	if t == nil || t.cell <= 0 || t.nx <= 0 || t.nz <= 0 {
		return 0, false
	}
	fx := (x - t.originX) / t.cell
	fz := (z - t.originZ) / t.cell
	gx := int(math.Floor(float64(fx)))
	gz := int(math.Floor(float64(fz)))
	if gx < 0 || gx >= t.nx || gz < 0 || gz >= t.nz {
		return 0, false
	}
	h00 := t.heights[gz*t.nx+gx]
	if h00 <= -5000 {
		return 0, false
	}
	// Smooth bilinear interpolation when all 4 neighbors are walkable
	if gx+1 < t.nx && gz+1 < t.nz {
		h10 := t.heights[gz*t.nx+(gx+1)]
		h01 := t.heights[(gz+1)*t.nx+gx]
		h11 := t.heights[(gz+1)*t.nx+(gx+1)]
		if h10 > -5000 && h01 > -5000 && h11 > -5000 {
			tx := fx - float32(gx)
			tz := fz - float32(gz)
			a := h00 + (h10-h00)*tx
			b := h01 + (h11-h01)*tx
			return a + (b-a)*tz, true
		}
	}
	return h00, true
}

type arenaModeConfig struct {
	active   bool
	brawl    bool
	pitch    float32
	yaw      float32
	camDist  float32
	fov      float32
	minZoom  float32
	maxZoom  float32
	ringOut  bool
	walls    bool
	circle   bool
	radius   float32
	xMin     float32
	xMax     float32
	zBack    float32
	zFront   float32
	terrain  *TerrainMap
}

func arenaGroundY(c *Char) float32 {
	if !arenaCfg.active || arenaCfg.terrain == nil || c == nil || !c.isPlayerType() || c.localscl <= 0 {
		return 0
	}
	h, ok := arenaCfg.terrain.heightAt(c.pos[0]*c.localscl, c.pos[2]*c.localscl)
	if !ok || h <= 0 {
		return 0
	}
	// In IKEMEN GO, negative Y is upward elevation above ground (0)
	return -h / c.localscl
}

func clampArenaFloor(c *Char, x, z float32) (float32, float32) {
	if !arenaCfg.active || c == nil || !c.isPlayerType() || c.localscl <= 0 {
		return x, z
	}
	wx := x * c.localscl
	wz := z * c.localscl
	if arenaCfg.walls {
		if arenaCfg.circle && arenaCfg.radius > 0 {
			d2 := wx*wx + wz*wz
			r2 := arenaCfg.radius * arenaCfg.radius
			if d2 > r2 && d2 > 0.0001 {
				scale := arenaCfg.radius / float32(math.Sqrt(float64(d2)))
				wx *= scale
				wz *= scale
			}
		} else {
			if arenaCfg.xMax > arenaCfg.xMin {
				if wx < arenaCfg.xMin {
					wx = arenaCfg.xMin
				} else if wx > arenaCfg.xMax {
					wx = arenaCfg.xMax
				}
			}
			if arenaCfg.zBack > 0 || arenaCfg.zFront > 0 {
				if wz < -arenaCfg.zBack {
					wz = -arenaCfg.zBack
				} else if wz > arenaCfg.zFront {
					wz = arenaCfg.zFront
				}
			}
		}
	}
	if arenaCfg.terrain != nil {
		h, valid := arenaCfg.terrain.heightAt(wx, wz)
		if !valid {
			return c.pos[0], c.pos[2]
		}
		// Allow jumping onto elevated rooftops/buildings when fighter altitude (-pos[1]*localscl) reaches within stepUp (24 units)!
		fighterAlt := -c.pos[1] * c.localscl
		if h > fighterAlt+24 {
			return c.pos[0], c.pos[2]
		}
	}
	return wx / c.localscl, wz / c.localscl
}

var (
	spriteDrawDepth float32
	arenaCfg        = arenaModeConfig{
		pitch:   24,
		yaw:     0,
		camDist: 2.0,
		minZoom: 0.45,
		maxZoom: 1.0,
		walls:   true,
	}
)

type depthTestRenderer interface {
	SetDepthTest(depthTest bool)
	SetDepthMask(depthMask bool)
}

func registerIkemenLab3D(l *lua.LState) {
	// modelNew(glbPath) -> *Model
	luaRegister(l, "modelNew", func(*lua.LState) int {
		path := strArg(l, 1)
		mdl, err := loadglTFModel(path)
		if err != nil {
			l.RaiseError("\nCan't load 3D model %v: %v\n", path, err.Error())
		}
		ud := l.NewUserData()
		ud.Value = mdl
		l.Push(ud)
		return 1
	})

	// bgCamera(bg, tx, ty, tz, yawDeg, pitchDeg, dist, fovDeg, k, near, far)
	luaRegister(l, "bgCamera", func(*lua.LState) int {
		bg, ok := toUserData(l, 1).(*BGDef)
		if !ok || bg == nil {
			userDataError(l, 1, bg)
		}
		tx := float32(numArg(l, 2))
		ty := float32(numArg(l, 3))
		tz := float32(numArg(l, 4))
		yawDeg := float64(numArg(l, 5))
		pitchDeg := float64(numArg(l, 6))
		dist := float32(numArg(l, 7))
		fovDeg := float32(numArg(l, 8))
		k := float32(numArg(l, 9))
		nearW := float32(numArg(l, 10))
		farW := float32(numArg(l, 11))

		if k <= 0 {
			k = 1
		}
		if fovDeg <= 0 {
			fovDeg = 30
		}
		if nearW <= 0 {
			nearW = 10
		}
		if farW <= nearW {
			farW = 20000
		}

		yaw := yawDeg * math.Pi / 180.0
		pitch := pitchDeg * math.Pi / 180.0
		cp := float32(math.Cos(pitch))
		sp := float32(math.Sin(pitch))
		dx := cp * float32(math.Sin(yaw))
		dy := sp
		dz := cp * float32(math.Cos(yaw))

		eye := mgl.Vec3{(tx + dx*dist) / k, (ty + dy*dist) / k, (tz + dz*dist) / k}
		target := mgl.Vec3{tx / k, ty / k, tz / k}
		up := mgl.Vec3{0, 1, 0}

		aspect := float32(16.0 / 9.0)
		if sys.scrrect[3] > 0 {
			aspect = float32(sys.scrrect[2]) / float32(sys.scrrect[3])
		}
		fovRad := fovDeg * math.Pi / 180.0
		proj := gfx.PerspectiveProjectionMatrix(fovRad, aspect, nearW/k, farW/k)
		view := mgl.LookAtV(eye, target, up)

		bg.hasCam = true
		bg.camProj = proj
		bg.camView = view
		bg.camVP = proj.Mul4(view)
		bg.camEye = [3]float32{eye[0], eye[1], eye[2]}
		bg.camK = k
		bg.fov = fovDeg
		bg.near = nearW / k
		bg.far = farW / k
		return 0
	})

	// bgProject(bg, x, h, z) -> sx, sy, depth, vis
	luaRegister(l, "bgProject", func(*lua.LState) int {
		bg, ok := toUserData(l, 1).(*BGDef)
		if !ok || bg == nil || !bg.hasCam {
			l.Push(lua.LNumber(0))
			l.Push(lua.LNumber(0))
			l.Push(lua.LNumber(1))
			l.Push(lua.LBool(false))
			return 4
		}
		x := float32(numArg(l, 2))
		h := float32(numArg(l, 3))
		z := float32(numArg(l, 4))
		k := bg.camK
		if k <= 0 {
			k = 1
		}
		clip := bg.camVP.Mul4x1(mgl.Vec4{x / k, h / k, z / k, 1})
		if clip[3] <= 0.0001 {
			l.Push(lua.LNumber(0))
			l.Push(lua.LNumber(0))
			l.Push(lua.LNumber(1))
			l.Push(lua.LBool(false))
			return 4
		}
		ndcX := clip[0] / clip[3]
		ndcY := clip[1] / clip[3]
		ndcZ := clip[2] / clip[3]
		sx := (ndcX + 1.0) * 0.5
		sy := (1.0 - ndcY) * 0.5
		depth := (ndcZ + 1.0) * 0.5
		vis := ndcX >= -1.25 && ndcX <= 1.25 && ndcY >= -1.25 && ndcY <= 1.25 && depth >= 0 && depth <= 1
		l.Push(lua.LNumber(sx))
		l.Push(lua.LNumber(sy))
		l.Push(lua.LNumber(depth))
		l.Push(lua.LBool(vis))
		return 4
	})

	// animSetDepth(anim, depth)
	luaRegister(l, "animSetDepth", func(*lua.LState) int {
		a, ok := toUserData(l, 1).(*Anim)
		if !ok || a == nil {
			userDataError(l, 1, a)
		}
		a.depth = float32(numArg(l, 2))
		return 0
	})

	// terrainNew(jsonPath) -> *TerrainMap
	luaRegister(l, "terrainNew", func(*lua.LState) int {
		path := strArg(l, 1)
		ter, err := loadTerrainMap(path)
		if err != nil {
			l.RaiseError("\nCan't load terrain %v: %v\n", path, err.Error())
		}
		ud := l.NewUserData()
		ud.Value = ter
		l.Push(ud)
		return 1
	})

	// terrainAt(ter, x, z) -> height or nil
	luaRegister(l, "terrainAt", func(*lua.LState) int {
		ter, ok := toUserData(l, 1).(*TerrainMap)
		if !ok || ter == nil {
			l.Push(lua.LNil)
			return 1
		}
		x := float32(numArg(l, 2))
		z := float32(numArg(l, 3))
		if h, valid := ter.heightAt(x, z); valid {
			l.Push(lua.LNumber(h))
		} else {
			l.Push(lua.LNil)
		}
		return 1
	})

	// ikKeysPressed() -> table of currently pressed key names (safe Android implementation)
	luaRegister(l, "ikKeysPressed", func(*lua.LState) int {
		tbl := l.NewTable()
		if k := sys.keyString; k != "" {
			tbl.Append(lua.LString(k))
		}
		l.Push(tbl)
		return 1
	})

	// ikJoystickPressed(joyIdx) -> table of pressed joystick buttons/axes
	luaRegister(l, "ikJoystickPressed", func(*lua.LState) int {
		tbl := l.NewTable()
		l.Push(tbl)
		return 1
	})

	// ArenaFree engine bindings
	luaRegister(l, "arenaFreeVersion", func(*lua.LState) int {
		l.Push(lua.LString("0.4.0-android"))
		return 1
	})

	// ArenaFree / ArenaBrawl engine bindings:
	// Accepts both setArenaMode(bool, paramsTable) and setArenaMode(paramsTable)
	luaRegister(l, "setArenaMode", func(*lua.LState) int {
		top := l.GetTop()
		if top == 0 {
			arenaCfg.active = false
			arenaCfg.brawl = false
			return 0
		}
		var tbl *lua.LTable
		if l.Get(1).Type() == lua.LTBool {
			arenaCfg.active = lua.LVAsBool(l.Get(1))
			if top >= 2 && l.Get(2).Type() == lua.LTTable {
				tbl = l.CheckTable(2)
			}
		} else if l.Get(1).Type() == lua.LTTable {
			tbl = l.CheckTable(1)
			arenaCfg.active = lua.LVAsBool(tbl.RawGetString("free"))
		} else {
			arenaCfg.active = false
		}
		if !arenaCfg.active {
			arenaCfg.brawl = false
			return 0
		}
		// Reset defaults before reading table overrides
		arenaCfg.brawl = false
		arenaCfg.pitch = 24
		arenaCfg.yaw = 0
		arenaCfg.camDist = 2.0
		arenaCfg.fov = 0
		arenaCfg.minZoom = 0.45
		arenaCfg.maxZoom = 1.0
		arenaCfg.ringOut = false
		arenaCfg.walls = true
		arenaCfg.circle = false
		arenaCfg.radius = 220
		arenaCfg.terrain = nil
		if tbl != nil {
			getNum := func(k string, def float32) float32 {
				v := tbl.RawGetString(k)
				if n, ok := v.(lua.LNumber); ok {
					return float32(n)
				}
				return def
			}
			arenaCfg.pitch = getNum("pitch", 24)
			arenaCfg.yaw = getNum("yaw", 0)
			arenaCfg.camDist = getNum("camDist", 2.0)
			arenaCfg.fov = getNum("fov", 0)
			arenaCfg.minZoom = getNum("minZoom", 0.45)
			arenaCfg.maxZoom = getNum("maxZoom", 1.0)
			arenaCfg.radius = getNum("radius", 220)
			arenaCfg.xMin = getNum("xMin", -260)
			arenaCfg.xMax = getNum("xMax", 260)
			arenaCfg.zBack = getNum("zBack", 95)
			arenaCfg.zFront = getNum("zFront", 75)
			if v := tbl.RawGetString("ringOut"); v != lua.LNil {
				arenaCfg.ringOut = lua.LVAsBool(v)
			}
			if v := tbl.RawGetString("walls"); v != lua.LNil {
				arenaCfg.walls = lua.LVAsBool(v)
			}
			if v := tbl.RawGetString("circle"); v != lua.LNil {
				arenaCfg.circle = lua.LVAsBool(v)
			}
			if tv := tbl.RawGetString("terrain"); tv.Type() == lua.LTString {
				if ter, err := loadTerrainMap(tv.String()); err == nil {
					arenaCfg.terrain = ter
				}
			}
			if bv := tbl.RawGetString("brawl"); bv != lua.LNil && lua.LVAsBool(bv) {
				arenaCfg.brawl = true
				if bt, ok := bv.(*lua.LTable); ok && arenaCfg.terrain == nil {
					for _, key := range []string{"stage", "terrain"} {
						if tv := bt.RawGetString(key); tv.Type() == lua.LTString {
							if ter, err := loadTerrainMap(tv.String()); err == nil {
								arenaCfg.terrain = ter
								break
							}
						}
					}
				}
			}
		}
		// Clamp yaw to [-35, 35] degrees so 3D stages never expose unmodeled back-wall voids
		if arenaCfg.yaw < -35 {
			arenaCfg.yaw = -35
		} else if arenaCfg.yaw > 35 {
			arenaCfg.yaw = 35
		}
		if arenaCfg.pitch < 0 {
			arenaCfg.pitch = 0
		} else if arenaCfg.pitch > 50 {
			arenaCfg.pitch = 50
		}
		return 0
	})

	luaRegister(l, "arenaInfo", func(*lua.LState) int {
		tbl := l.NewTable()
		tbl.RawSetString("active", lua.LBool(arenaCfg.active))
		tbl.RawSetString("free", lua.LBool(arenaCfg.active))
		tbl.RawSetString("brawl", lua.LBool(arenaCfg.brawl))
		tbl.RawSetString("pitch", lua.LNumber(arenaCfg.pitch))
		tbl.RawSetString("yaw", lua.LNumber(arenaCfg.yaw))
		tbl.RawSetString("camDist", lua.LNumber(arenaCfg.camDist))
		l.Push(tbl)
		return 1
	})
}
