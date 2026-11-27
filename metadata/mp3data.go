package metadata

// This file ports lib/rbcodec/metadata/mp3data.c: MPEG audio frame headers
// and the Xing/Info/VBRI headers that give a stream's length and bitrate.
// "unsigned long" is 32 bits on the players, so it is uint32 here.

const (
	syncMask       = uint32(0x7ff) << 21
	versionMask    = uint32(3) << 19
	layerMask      = uint32(3) << 17
	bitrateMask    = uint32(0xf) << 12
	samplerateMask = uint32(3) << 10
	paddingMask    = uint32(1) << 9
	chanModeMask   = uint32(3) << 6

	vbrHeaderMaxSize = 180

	mpegVersion1  = 0
	mpegVersion2  = 1
	mpegVersion25 = 2

	vbrFramesFlag  = 0x01
	vbrBytesFlag   = 0x02
	vbrTOCFlag     = 0x04
	vbrQualityFlag = 0x08
)

var mpegVersionTable = [4]int{mpegVersion25, -1, mpegVersion2, mpegVersion1}

var mpegBitrates = [5][16]int{
	{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0}, // V1 L1
	{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0},    // V1 L2
	{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},     // V1 L3
	{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0},    // V2 L1
	{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},         // V2 L2+L3
}

var mpegBitrateTable = [3][3]int{{0, 1, 2}, {3, 4, 4}, {3, 4, 4}}

var mpegFreqTable = [3][3]int{
	{44100, 48000, 32000},
	{22050, 24000, 16000},
	{11025, 12000, 8000},
}

// mp3info is struct mp3info (the fields Rockbox's metadata uses).
type mp3info struct {
	version, layer, bitrate, frequency int
	padding, channelMode               int
	frameSize, frameSamples            int
	ftNum, ftDen                       int

	isVBR, hasTOC         bool
	frameCount, byteCount uint32
	fileTime              uint32
	encDelay, encPadding  int
}

func bytes2int(b0, b1, b2, b3 byte) uint32 {
	return uint32(b0)<<24 | uint32(b1)<<16 | uint32(b2)<<8 | uint32(b3)
}

// isMP3FrameHeader is is_mp3frameheader.
func isMP3FrameHeader(head uint32) bool {
	switch {
	case head&syncMask != syncMask,
		head&versionMask == 1<<19,
		head&layerMask == 0,
		head&bitrateMask == bitrateMask,
		head&bitrateMask == 0,
		head&samplerateMask == samplerateMask:
		return false
	}
	return true
}

// parseHeader is mp3headerinfo.
func (info *mp3info) parseHeader(header uint32) bool {
	info.version = mpegVersionTable[(header&versionMask)>>19]
	if info.version < 0 {
		return false
	}
	info.layer = 3 - int((header&layerMask)>>17)
	if info.layer == 3 {
		return false
	}
	bitindex := (header & bitrateMask) >> 12
	info.bitrate = mpegBitrates[mpegBitrateTable[info.version][info.layer]][bitindex]
	if info.bitrate == 0 {
		return false
	}
	freqindex := int((header & samplerateMask) >> 10)
	if freqindex == 3 {
		return false
	}
	info.frequency = mpegFreqTable[info.version][freqindex]
	info.padding = 0
	if header&paddingMask != 0 {
		info.padding = 1
	}
	if info.layer == 0 {
		info.frameSamples = 384
		info.frameSize = (12000*info.bitrate/info.frequency + info.padding) * 4
	} else {
		if info.version > mpegVersion1 && info.layer == 2 {
			info.frameSamples = 576
		} else {
			info.frameSamples = 1152
		}
		info.frameSize = (1000/8)*info.frameSamples*info.bitrate/info.frequency + info.padding
	}
	switch {
	case freqindex != 0:
		info.ftDen = 1
	case info.layer == 0:
		info.ftDen = 147
	default:
		info.ftDen = 49
	}
	info.ftNum = 1000 * info.ftDen * info.frameSamples / info.frequency
	info.channelMode = int((header & chanModeMask) >> 6)
	return true
}

func headersHaveSameType(h1, h2 uint32) bool {
	const mask = syncMask | versionMask | layerMask | samplerateMask
	h1 &= mask
	h2 &= mask
	return h1 == 0 || h1 == h2
}

// readUint32BE is read_uint32be_mp3data: 0 unless all four bytes were read.
func readUint32BE(fd *cfile) uint32 {
	var b [4]byte
	if fd.read(b[:]) != 4 {
		return 0
	}
	return bytes2int(b[0], b[1], b[2], b[3])
}

// findNextFrame is __find_next_frame with fileread and reference_header 0.
// With single false it looks for two consecutive headers of the same type
// and leaves the file just after the first one's header.
func findNextFrame(fd *cfile, maxOffset int, single bool) (header uint32, offset int) {
	pos := 0
	var c [1]byte
	for {
		header <<= 8
		if fd.read(c[:]) == 0 {
			return 0, 0
		}
		header |= uint32(c[0])
		pos++
		if maxOffset > 0 && pos > maxOffset {
			return 0, 0
		}
		if !isMP3FrameHeader(header) {
			continue
		}
		if single {
			break
		}
		var info mp3info
		if !info.parseHeader(header) {
			continue
		}
		fd.lseek(int64(info.frameSize-4), seekCur)
		ref := readUint32BE(fd)
		if headersHaveSameType(header, ref) {
			fd.lseek(int64(-info.frameSize), seekCur)
			break
		}
		fd.lseek(-4, seekCur)
		pos += info.frameSize - 4
	}
	return header, pos - 4
}

// nextHeaderInfo is get_next_header_info.
func nextHeaderInfo(fd *cfile, bytecount *int, info *mp3info, single bool) int {
	header, tmp := findNextFrame(fd, 0x100000, single)
	if header == 0 {
		return -1
	}
	if !info.parseHeader(header) {
		return -2
	}
	*bytecount += tmp
	return 0
}

// fileTime is the frame_count to milliseconds step of get_xing_info and
// get_vbri_info.
func (info *mp3info) setFileTime() {
	num, den := uint32(info.ftNum), uint32(info.ftDen)
	if info.frameCount <= ^uint32(0)/num {
		info.fileTime = info.frameCount * num / den
	} else {
		info.fileTime = info.frameCount / den * num
	}
}

// xingInfo is get_xing_info.
func (info *mp3info) xingInfo(buf []byte) {
	i := 8
	info.isVBR = string(buf[:4]) == "Xing"
	if buf[7]&vbrFramesFlag != 0 {
		info.frameCount = bytes2int(buf[i], buf[i+1], buf[i+2], buf[i+3])
		info.setFileTime()
		i += 4
	}
	if buf[7]&vbrBytesFlag != 0 {
		info.byteCount = bytes2int(buf[i], buf[i+1], buf[i+2], buf[i+3])
		i += 4
	}
	if info.fileTime != 0 && info.byteCount != 0 {
		if info.byteCount <= ^uint32(0)/8 {
			info.bitrate = int(info.byteCount * 8 / info.fileTime)
		} else if d := info.fileTime >> 3; d != 0 { // the player divides by zero
			info.bitrate = int(info.byteCount / d)
		}
	}
	if buf[7]&vbrTOCFlag != 0 {
		info.hasTOC = true
		i += 100
	}
	if buf[7]&vbrQualityFlag != 0 {
		i += 4
	}
	i += 21
	info.encDelay = int(buf[i])<<4 | int(buf[i+1]>>4)
	info.encPadding = int(buf[i+1]&0xf)<<8 | int(buf[i+2])
	if !(info.encDelay <= 2880 && info.encPadding <= 2*1152) {
		info.encDelay = -1
		info.encPadding = -1
	}
}

// vbriInfo is get_vbri_info.
func (info *mp3info) vbriInfo(buf []byte) {
	info.isVBR = true
	info.hasTOC = false
	info.byteCount = bytes2int(buf[10], buf[11], buf[12], buf[13])
	info.frameCount = bytes2int(buf[14], buf[15], buf[16], buf[17])
	info.setFileTime()
	// The player divides by zero (and crashes) when the time is zero.
	if info.byteCount <= ^uint32(0)/8 {
		if info.fileTime != 0 {
			info.bitrate = int(info.byteCount * 8 / info.fileTime)
		}
	} else if d := info.fileTime >> 3; d != 0 {
		info.bitrate = int(info.byteCount / d)
	}
}

// mp3FileInfo is get_mp3file_info. It returns the number of bytes between
// the file position and the first audio frame, or a negative error.
func mp3FileInfo(fd *cfile, info *mp3info) int {
	var frame [vbrHeaderMaxSize]byte
	bytecount := 0
	*info = mp3info{encDelay: -1, encPadding: -1}

	if r := nextHeaderInfo(fd, &bytecount, info, true); r != 0 {
		return r
	}
	bufSize := min(info.frameSize-4, len(frame))
	fd.read(frame[:bufSize])
	fd.lseek(int64(info.frameSize-4-bufSize), seekCur)

	var vbr []byte
	if info.version == mpegVersion1 {
		if info.channelMode == 3 {
			vbr = frame[17:]
		} else {
			vbr = frame[32:]
		}
	} else {
		if info.channelMode == 3 {
			vbr = frame[9:]
		} else {
			vbr = frame[17:]
		}
	}

	switch string(vbr[:4]) {
	case "Xing", "Info":
		bytecount += info.frameSize
		if r := nextHeaderInfo(fd, &bytecount, info, false); r != 0 {
			return r
		}
		info.xingInfo(vbr)
	case "VBRI":
		bytecount += info.frameSize
		if r := nextHeaderInfo(fd, &bytecount, info, false); r != 0 {
			return r
		}
		info.vbriInfo(vbr)
	default:
		offset := fd.lseek(int64(-info.frameSize), seekCur)
		if r := nextHeaderInfo(fd, &bytecount, info, false); r != 0 {
			return r
		}
		info.byteCount = uint32(fd.size - int64(getid3v1len(fd)) - offset - int64(bytecount))
	}
	return bytecount
}
