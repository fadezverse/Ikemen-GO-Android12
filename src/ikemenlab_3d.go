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

var (
	spriteDrawDepth float32
	arenaFreeActive bool
	arenaBrawlOn    bool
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

	luaRegister(l, "setArenaMode", func(*lua.LState) int {
		if l.GetTop() >= 1 && l.Get(1).Type() == lua.LTTable {
			t := l.CheckTable(1)
			arenaFreeActive = lua.LVAsBool(t.RawGetString("free"))
			brawlVal := t.RawGetString("brawl")
			arenaBrawlOn = brawlVal != lua.LNil && lua.LVAsBool(brawlVal)
		} else {
			arenaFreeActive = false
			arenaBrawlOn = false
		}
		return 0
	})

	luaRegister(l, "arenaInfo", func(*lua.LState) int {
		tbl := l.NewTable()
		tbl.RawSetString("active", lua.LBool(arenaFreeActive))
		tbl.RawSetString("free", lua.LBool(arenaFreeActive))
		tbl.RawSetString("brawl", lua.LBool(arenaBrawlOn))
		l.Push(tbl)
		return 1
	})
}
