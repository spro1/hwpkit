# hwpkit 구현 설계

> 구현 기록입니다. 1~11절은 구현 전에 세운 계획이고, 12절 이후가 실제 결과와 바뀐 점입니다. 현재 구조는 [architecture.ko.md](architecture.ko.md)를 보세요.

- 기준 문서: `design.ko.md` (2026-11-29 초안)
- 범위: v0.1(HWPX)은 바로 코딩할 수 있는 수준, v0.2(HWP 5.0)는 뼈대와 검증할 항목
- 표시: **[검증]** 은 기억에 의존한 규격 세부값. 실제 파일이나 한컴 규격과 대조한 뒤 확정

## 1. 결정 (설계 문서 12절)

| 항목 | 결정 | 이유 |
|---|---|---|
| 수요 확인 | 반나절만 쓰고 v0.1은 그대로 착수 | v0.1은 HWPX만이라 작다. 결과는 v0.2(작업량의 절반 이상) 착수 여부에만 쓴다 |
| `hanpama/hwp` 재확인 | 코드 첫 줄 전에 저장소 확인 | Markdown과 문서 모델이 이미 있으면 새로 만들지 않고 기여 |
| CFB 리더 | `richardlehane/mscfb` 사용. v0.2에서 결정 | v0.1에는 CFB가 없다. 퍼징에서 순환이나 과다 할당이 나오면 그때 직접 구현(읽기 전용 약 250줄) |
| 이름 | `hwpkit` | 기본안 유지 |
| 병합 표 | HTML 기본(`TablesAuto`) | 기본안 유지 |

## 2. 설계 문서에서 바꾸는 것

| 설계 문서 | 구현 | 이유 |
|---|---|---|
| `internal/hwpx`, `internal/hwp5` 패키지 | 루트 패키지 안의 `hwpx_*.go`, `hwp5_*.go` 파일 | 파서가 루트의 모델 타입을 만들어야 하는데, 루트가 파서를 부르므로 패키지를 나누면 import 순환. 모델을 internal로 빼고 별칭을 거는 것보다 파일 접두사가 단순 |
| `jsonout/` 패키지 | 삭제. 모델이 `MarshalJSON` 구현 | `json.NewEncoder(w).Encode(doc)` 한 줄이면 됨 |
| `text/` 패키지 | 삭제. `doc.WriteText(w)` | 옵션이 없어 패키지가 필요 없음 |
| `Paragraph.Notes` | `Run.Note *Note` | Markdown `[^n]`을 찍으려면 문단 안 위치가 필요 |
| `Image.Open()`을 위해 파일을 열어 둠 | `OpenFile`이 파일 전체를 메모리로 읽음 | `Close()`가 필요 없어지고 3절의 사용 예와 일치. 크기는 `Limits.MaxFileSize`로 제한 |
| 퍼징 진입점 3개 | `FuzzOpen` 하나로 시작 | 두 형식 모두 `Open`을 지나감. 레코드 파서 전용은 v0.2에서 추가 |

## 3. 저장소 구조 (v0.1)

```
go.mod                 module github.com/<계정>/hwpkit, go 1.23, 의존성 0
doc.go model.go        Document, Section, Block 구현체, Run, Note, Meta
json.go                MarshalJSON (type 판별자, 위치 id)
open.go                Open, OpenFile, 형식 판별, Limits, 오류, recover
text.go                WriteText, Paragraph.Text
hwpx_pkg.go            ZIP, content.hpf, 암호화 감지, BinData 조회
hwpx_header.go         header.xml → 스타일 표
hwpx_section.go        sectionN.xml → []Block
md/md.go md/table.go   Markdown 출력
cmd/hwpkit/main.go     CLI (표준 flag)
testdata/<이름>/       풀어 놓은 HWPX 트리 + want.md, want.json, want.txt
testdata/real/*.hwpx   한글에서 직접 저장한 파일
```

## 4. 공개 API

```go
package hwpkit

func Open(r io.ReaderAt, size int64, opts ...Option) (*Document, error)
func OpenFile(path string, opts ...Option) (*Document, error) // ReadFile + Open
func WithLimits(l Limits) Option

type Limits struct {
    MaxFileSize     int64 // 기본 512MB
    MaxDecompressed int64 // 기본 512MB. 문서 전체가 공유하는 예산
    MaxDepth        int   // 기본 32. 표 안의 표, 각주 안의 표
}

var (
    ErrNotHWP             = errors.New("hwpkit: not an HWP/HWPX file")
    ErrUnsupportedVersion = errors.New("hwpkit: unsupported format version")
    ErrEncrypted          = errors.New("hwpkit: document is encrypted")
    ErrLimit              = errors.New("hwpkit: size or depth limit exceeded")
    ErrMalformed          = errors.New("hwpkit: malformed document")
)
```

모델은 설계 문서 4절에 아래만 더한다.

```go
type Run struct {
    Text                                      string
    Bold, Italic, Underline, Strike, Sup, Sub bool
    Link                                      string
    Note                                      *Note // nil이 아니면 이 위치의 각주·미주 참조. Text는 빈 문자열
}
type Note     struct{ Kind NoteKind; Blocks []Block } // Footnote, Endnote
type ListInfo struct{ Ordered bool; Depth int }
type Cell     struct{ Row, Col, RowSpan, ColSpan int; Blocks []Block }
type Image    struct{ Name, MediaType, Alt string; open func() (io.ReadCloser, error) }

func (d *Document) Blocks() []Block // 모든 섹션의 Body를 이어 붙임
func (i *Image) Open() (io.ReadCloser, error)
```

### 두 파서가 지켜야 하는 정규화 규칙

v0.2의 "같은 모델" 테스트가 성립하려면 지금 정해야 한다.

1. 표, 이미지, 수식은 두 형식 모두 문단 안에 박혀 있다. 모델에서는 **그 문단 뒤에 오는 형제 블록**으로 내보낸다.
2. 개체만 담고 글자가 없는 문단은 버린다. 진짜 빈 문단은 남긴다.
3. 서식이 같은 이웃 런은 합친다.
4. 줄 바꿈은 `\n`, 탭은 `\t`, 묶음 빈칸과 고정폭 빈칸은 일반 빈칸.
5. 개요 번호와 자동 번호는 파일에 글자로 들어 있지 않다. 만들어 넣지 않는다 (알려진 한계로 README에 기재).
6. 해석하지 않은 개체는 `Unknown{CtrlID}`. HWPX는 요소 이름, HWP 5.0은 컨트롤 ID 4글자.

## 5. HWPX 읽기

### 5.1 판별 (`open.go`)

앞 8바이트만 읽는다.

- `D0 CF 11 E0…` → v0.1에서는 `ErrUnsupportedVersion` (v0.2에서 HWP 5.0 분기)
- `PK\x03\x04` → `archive/zip`으로 열어 `mimetype`이 `application/hwp+zip`이거나 `Contents/content.hpf`가 있으면 HWPX
- `HWP Document File V` 로 시작 → `ErrUnsupportedVersion`
- 그 외 `ErrNotHWP`

`Open` 본체는 `defer`에서 `recover`해 `ErrMalformed`로 감싼다.

### 5.2 패키지 (`hwpx_pkg.go`)

1. `META-INF/manifest.xml`에 `encryption-data` 요소가 있으면 `ErrEncrypted` **[검증]**
2. `Contents/content.hpf`의 manifest에서 `id → (href, media-type)` 표를 만들고, spine 순서로 섹션 파일 목록을 얻는다. spine이 비면 `Contents/section<N>.xml`을 번호순으로 읽는다.
3. ZIP 항목은 모두 `budgetReader`를 통해 읽는다. 헤더의 `UncompressedSize64`는 믿지 않고 실제로 읽은 바이트를 센다. 예산을 넘으면 `ErrLimit`.
4. 이미지는 `binaryItemIDRef` → 위 표 → ZIP 항목. `Image.open`은 그 항목을 여는 클로저.

### 5.3 header.xml (`hwpx_header.go`)

요소는 **로컬 이름으로만** 비교한다. 네임스페이스 URI가 규격 판(2011, 2016)마다 달라서다.

| 읽는 것 | 위치 **[검증]** | 쓰는 곳 |
|---|---|---|
| 글자 모양 | `charPr@id`, 자식 `bold`, `italic`, `underline@type≠NONE`, `strikeout@shape≠NONE`, `supscript`, `subscript` | `Run` 서식 |
| 문단 모양 | `paraPr@id`, 자식 `heading@type`(`OUTLINE`/`NUMBER`/`BULLET`/`NONE`), `@level`(0부터) | `Level`, `List` |
| 스타일 | `style@id`, `@name`, `@engName` | 제목 판정 2순위 |

제목 판정 (설계 5.4):

```go
// OUTLINE이면 level+1. 아니면 스타일 이름이 `^(개요|Outline|Heading) ?(\d)$`이면 그 숫자, "제목"/"Title"이면 1.
// NUMBER/BULLET이면 List{Ordered: type==NUMBER, Depth: level}.
```

### 5.4 section XML (`hwpx_section.go`)

`xml.Decoder` 토큰 스트림 위의 재귀 하강. 함수 하나가 요소 하나를 맡고, 모르는 요소는 `d.Skip()`. 모든 함수가 `depth`를 받고 `MaxDepth`를 넘으면 `ErrLimit`.

| 요소 **[검증]** | 처리 |
|---|---|
| `p@paraPrIDRef,@styleIDRef` | `Paragraph`. 4절 규칙 1, 2 적용 |
| `run@charPrIDRef` | 서식 조회 |
| `t` | 글자. 자식 `lineBreak`→`\n`, `tab`→`\t`, `nbSpace`/`fwSpace`→빈칸, 나머지 자식은 건너뜀 |
| `tbl` → `tr` → `tc` | `Table`. `tc`의 `cellAddr@rowAddr,@colAddr`, `cellSpan@rowSpan,@colSpan`, 내용은 `subList` 아래 `p` |
| `tbl/caption/subList` | `Table.Caption` |
| `pic` 아래 `img@binaryItemIDRef` | `Image` |
| `equation/script` | `Equation` |
| `ctrl/footNote`, `ctrl/endNote` | `Run{Note}`. 내용은 `subList` |
| `ctrl/header`, `ctrl/footer` | `Section.Header`, `Footer` |
| `ctrl/fieldBegin@type=HYPERLINK` … `fieldEnd` | 사이 런에 `Link`. URL은 `parameters` 아래 **[검증]** |
| `secPr`, `linesegarray`, `ctrl/colPr`, `ctrl/pageNum` 등 레이아웃 | 조용히 건너뜀 (목록을 상수 집합으로 둠) |
| `run`의 그 밖의 자식 (`rect`, `ellipse`, `container`, `ole` …) | `Unknown{요소 이름}` |

`encoding/xml`은 DTD 엔티티를 확장하지 않으므로 엔티티 폭탄 대응은 따로 필요 없다.

## 6. 출력

### 6.1 Markdown (`md/`)

```go
type Options struct {
    Tables        TableMode // TablesAuto(기본), TablesGFM
    AssetDir      string    // 비어 있으면 `[이미지: 이름]`
    AssetPrefix   string    // 링크에 붙일 경로. 기본은 AssetDir
    HeaderFooter  bool
}
func Render(w io.Writer, doc *hwpkit.Document, o Options) error
```

- 글자 이스케이프: `\ * _ [ ] < > |`와 줄 첫머리의 `# - + >`, `숫자.`
- 제목: `Level` 1~6은 `#`, 7은 굵은 문단
- 목록: `Depth*2`칸 들여쓰기 + `- ` 또는 `1. `
- 서식: 굵게 `**`, 기울임 `*`, 취소선 `~~`. 밑줄·위첨자·아래첨자는 `<u>`, `<sup>`, `<sub>`
- 표 분기: 병합이 하나도 없고 모든 셀이 문단뿐이면 GFM. 셀 안 줄 바꿈은 `<br>`, `|`는 `\|`. 첫 행을 머리 행으로 쓴다.
  그 외에는 `TablesAuto`면 `<table>`(`rowspan`, `colspan`, 셀 안 블록은 HTML로 재귀), `TablesGFM`이면 격자에 값을 반복해 채우고 셀 안 블록은 텍스트로 편다.
- 각주: 나오는 순서대로 번호를 매겨 `[^n]`, 문서 끝에 `[^n]: …`
- 이미지 저장: 파일 이름은 `filepath.Base` 후 `[A-Za-z0-9._-]` 밖의 글자를 `_`로. 결과 경로가 `AssetDir` 안인지 `filepath.Rel`로 확인하고 아니면 오류. 이름이 겹치면 순번을 붙인다.
- `Unknown`: `<!-- hwpkit: unsupported control 'xxxx' -->`

### 6.2 JSON (`json.go`)

```json
{"meta": {"format": "HWPX", "version": "1.4", "title": "…"},
 "sections": [{"body": [
   {"type": "paragraph", "id": "s0/b0", "level": 1, "runs": [{"text": "제목"}]},
   {"type": "table", "id": "s0/b1", "rows": [[{"row":0,"col":0,"rowSpan":2,"colSpan":1,"blocks":[…]}]]}
 ]}]}
```

`id`는 직렬화하면서 `s<섹션>/b<본문 순번>`으로 매긴다. 모델에는 저장하지 않는다. 셀과 각주 안의 블록에는 `id`가 없다.

### 6.3 평문 (`text.go`)

문단은 한 줄, 표는 행마다 한 줄에 셀을 탭으로 구분, 이미지와 `Unknown`은 생략. `hwpkit.Preview`는 `PrvText`가 HWP 5.0에만 있으므로 v0.2.

## 7. CLI (`cmd/hwpkit`)

```
hwpkit md   <파일> [-o 출력] [--assets 폴더] [--tables auto|gfm] [--header-footer]
hwpkit json <파일> [-o 출력]
hwpkit text <파일> [-o 출력]
hwpkit info <파일>
```

`flag.NewFlagSet`을 하위 명령마다 하나씩. 종료 코드: 0 성공, 1 읽기 실패, 2 사용법 오류. `info`의 문단·표·이미지 수는 모델을 한 번 훑어 센다.

## 8. 테스트

| 종류 | 방법 |
|---|---|
| 골든 | `testdata/<이름>/` 트리를 테스트가 메모리에서 ZIP으로 묶어 `Open` → `want.md`, `want.json`, `want.txt`와 비교. `go test -update`로 갱신 |
| 실물 | `testdata/real/*.hwpx`도 같은 방식으로 골든 비교 |
| 안전성 | 예산 초과 ZIP, 깊이 40의 중첩 표, `../` 이름의 이미지, 암호화 manifest → 각각 기대한 오류 |
| 퍼징 | `FuzzOpen(data []byte)`. 시드는 위 픽스처. 통과 조건은 패닉 없음과 `ErrLimit` 이내 메모리. CI에서 `-fuzztime=60s` |

손으로 쓴 트리 픽스처: `basic`(제목·서식·목록), `table-simple`, `table-merged`, `table-nested`, `notes`, `image`, `link-equation`, `unknown`, `header-footer`.

**손으로 쓴 XML만으로는 5절의 [검증] 항목을 확인할 수 없다.** 한글에서 저장한 실물 파일이 최소 하나 필요하다 (설계 9절의 표 병합, 중첩 표, 각주, 이미지, 개요 수준, 다단을 한 문서에). 이 파일은 v0.2에서 `.hwp`로도 저장해 모델 일치 테스트에 다시 쓴다.

## 9. v0.1 작업 순서

| # | 작업 | 끝났다는 증거 |
|---|---|---|
| 0 | `hanpama/hwp` 저장소 확인, 한컴 규격 고지 문구 확인, 실물 픽스처 저장 | 계속 진행 여부 결정, `testdata/real/all.hwpx` |
| 1 | `model.go`, `open.go`(판별, Limits, 오류) | 판별 표 테스트 |
| 2 | `hwpx_pkg.go` + 실물 파일의 XML을 눈으로 보고 5절 [검증] 확정 | 섹션 목록과 이미지 표가 나옴 |
| 3 | `hwpx_header.go`, `hwpx_section.go`의 문단·런 | `basic` 골든(평문) |
| 4 | 표, 이미지, 각주, 링크, 수식, 머리말, Unknown | 나머지 픽스처 골든(JSON) |
| 5 | `md/` | Markdown 골든 |
| 6 | CLI, `info` | 실물 파일로 네 명령 실행 |
| 7 | 안전성 테스트, `FuzzOpen`, CI, README(한계와 규격 고지) | 퍼징 10분 무사고 |

## 10. v0.2 뼈대 (HWP 5.0)

추가 파일: `hwp5_header.go`, `hwp5_record.go`, `hwp5_docinfo.go`, `hwp5_body.go`. 아래 값은 전부 **[검증]**.

**FileHeader** (256바이트): 0~31 서명 `HWP Document File`, 32~35 버전(바이트마다 한 자리), 36~39 속성. bit0 압축, bit1 암호 → `ErrEncrypted`, bit2 배포용 → v0.3 전까지 `ErrEncrypted`.

**스트림**: 압축 비트가 있으면 `flate.NewReader`(zlib 헤더 없음)를 `budgetReader`로 감싼다.

**레코드**: `uint32` 헤더에서 태그 10비트, 레벨 10비트, 크기 12비트. 크기가 `0xFFF`면 다음 `uint32`가 실제 크기. 크기가 남은 길이보다 크면 `ErrMalformed`. 레벨로 트리를 만들되 깊이는 `MaxDepth`.

| 태그 | 값 | 쓰는 곳 |
|---|---|---|
| `BIN_DATA` | 18 | 이미지 id → `BinData/BIN%04X.<확장자>` |
| `CHAR_SHAPE` | 21 | 굵게, 기울임, 밑줄, 취소선, 첨자 비트 |
| `PARA_SHAPE` | 25 | 속성1의 머리 종류(개요/번호/글머리표)와 수준 |
| `STYLE` | 26 | 이름, 문단 모양 id |
| `PARA_HEADER` / `PARA_TEXT` / `PARA_CHAR_SHAPE` | 66 / 67 / 68 | 문단, 글자, (위치, 글자 모양 id) 쌍 |
| `CTRL_HEADER` / `LIST_HEADER` | 71 / 72 | 컨트롤, 셀·각주·머리말의 문단 목록 |
| `TABLE` | 77 | 행·열 수 |
| `SHAPE_COMPONENT_PICTURE` | 85 | BinData id |
| `EQEDIT` | 88 | 수식 스크립트 |

**제어 문자** (설계 문서가 꼽은 가장 위험한 곳). `PARA_TEXT`는 UTF-16LE 코드 단위 배열이고 표 하나로 처리한다.

| 코드 | 폭 | 처리 |
|---|---|---|
| 0, 13, 24~29 | 1 | 버림 (24 하이픈은 `-`) |
| 10 | 1 | `\n` |
| 30, 31 | 1 | 빈칸 |
| 9 | 8 | `\t` |
| 4~8, 19, 20 | 8 | 버림 (4는 필드 끝) |
| 1~3, 11, 12, 14~18, 21~23 | 8 | 확장 컨트롤. **n번째 확장 컨트롤 = 그 문단의 n번째 `CTRL_HEADER`** |

글자 모양 위치는 코드 단위 기준이므로, 런을 자를 때 폭 8짜리를 8로 세야 한다. 이 표와 위치 계산은 바이트 픽스처 단위 테스트와 전용 퍼징(`FuzzParaText`)을 붙인다.

**컨트롤 ID**: 4글자를 뒤집어 저장한 `uint32`. `tbl `, `gso `, `fn  `, `en  `, `eqed`, `head`, `foot`, `%hlk`(하이퍼링크 필드). 그 밖은 `Unknown`. `secd`, `cold` 등 레이아웃은 조용히 건너뜀.

**표**: `CTRL_HEADER(tbl )` 아래 `TABLE`, 이어서 셀마다 `LIST_HEADER`(문단 수, 열·행 주소, 열·행 병합). 셀 문단이 `LIST_HEADER`의 자식인지 같은 레벨의 뒤따르는 형제인지가 불확실하므로, 문단 수만큼 뒤따르는 `PARA_HEADER`를 가져가는 방식으로 양쪽을 다 받는다.

**완료 기준**: `all.hwp`와 `all.hwpx`의 `Document`가 같다. 비교 전에 `Meta`와 이미지 이름은 빼고, 런을 합친 텍스트·수준·목록·표 격자·각주만 본다.

## 11. 하지 않는 것

설계 문서의 비목표에 더해 v0.1에서 빼는 것: `GovBullets`와 머리말·꼬리말의 쪽 구분(v0.3), `Preview`(v0.2), 글상자·도형 안 글자(`Unknown`으로 표시), 스트리밍 API, 출력기 플러그인 구조, 설정 파일.

## 12. v0.1 구현 결과 (2026-11-29)

### 실물 HWPX로 확인한 것 (한글 12, xmlVersion 1.5)

- 확정: `mimetype`=`application/hwp+zip`, `content.hpf`의 manifest/spine, `charPr`의 `bold`·`italic`·`underline@type`·`strikeout@shape`·`supscript`, `paraPr/heading@type,@level`(0부터), `style@name,@engName`, `tbl/tr/tc/subList`, `cellAddr`, `cellSpan`, `caption/subList`, `pic` 아래 `hc:img@binaryItemIDRef`, `equation/script`, `ctrl/footNote/subList`, `fieldBegin`/`fieldEnd`, `t` 안의 `lineBreak`·`tab`·`fwSpace`·`titleMark`
- 규격과 다른 점: 취소선이 없는 글자 모양에도 `strikeout shape="3D"`가 붙음 → `NONE`과 `3D`는 취소선 아님으로 처리
- 각주 본문 첫머리에 `autoNum` 컨트롤과 빈칸이 들어감 → 빈칸을 지움
- 미확인: `HYPERLINK` 필드의 URL 형식, `header`/`footer` 컨트롤 이름, `manifest.xml`의 암호화 표시. 실물 표본에 없었음

### 설계에서 바뀐 것

- `text.go`를 따로 두지 않고 `model.go`의 `WriteText`, `Cell.Text`로 합침
- `Image.HasData()` 추가. 그림 데이터가 없으면 `md`가 오류 대신 `[이미지: 이름]`을 씀
- 이미지 저장은 그림 이름 기준으로 한 번만 함 (같은 그림을 여러 번 써도 파일 하나)
- `md`의 표 격자는 셀 수와 병합 넓이 합계 모두 `1<<20` 상한. 퍼징에서 병합 크기를 부풀린 셀 여러 개로 렌더링이 사실상 멈추는 입력을 찾아 막음

### 수치

- 실물 문서 1건(본문 1,049KB Markdown, 문단 24,106, 표 499, 그림 18): `info` 0.7초

## 13. v0.2 구현 결과 (2026-11-29)

### 결정

- CFB 리더는 `mscfb` 대신 직접 구현 (`cfb.go`, 읽기 전용). 의존성 0을 지키고, 모든 개수·체인·크기를 파일 크기와 `Limits`로 직접 묶기 위해서
- 패키지는 v0.1과 같이 루트의 `hwp5*.go` 파일. DocInfo는 HWPX와 같은 `header` 구조로 채워 제목·목록 판정 코드를 공유

### 실물 .hwp 16개로 확인한 것 (5.0.3.4 ~ 5.1.1.0)

- 확정: FileHeader 오프셋(버전 32, 속성 36), 레코드 헤더 비트, 태그 값 전부(10절 표), CHAR_SHAPE 속성 오프셋 46, PARA_SHAPE 머리 종류(23~24비트)·수준(25~27비트), STYLE 이름 순서, 그림 BinItem 오프셋 71, BinData 스트림 이름 `BIN%04X.ext`, 셀 LIST_HEADER의 열·행·병합 오프셋 8~15
- 레코드 배치: 표는 `CTRL_HEADER(tbl)` 아래 `TABLE` → 셀마다 `LIST_HEADER`, 셀 문단은 LIST_HEADER와 **같은 레벨**. 글상자는 `SHAPE_COMPONENT` 아래 `LIST_HEADER` + 같은 레벨 문단. 묶음 개체(`$con`)는 SHAPE_COMPONENT가 중첩
- 검증 방법: 한글이 저장한 미리보기(PrvText)의 단어가 추출 결과에 있는지 대조. 16개 중 7개 100%, 8개 95.7%(90/94), 1개 99.6%(230/231). 100%가 아닌 9개는 미리보기가 옛 내용으로 남은 경우(본문에서 고친 회사명, 띄어쓰기를 고친 제목). 0바이트 파일 1개는 `ErrNotHWP`로 거부(정상)
- 메타데이터: `\x05HwpSummaryInformation` 속성 집합에서 제목·작성자·생성일
- 미확인: 표 캡션 LIST_HEADER의 위치(실물에 캡션 없음. TABLE 앞이라고 가정), 하이퍼링크 명령 문자열 형식

### 모델 일치

같은 .hwp/.hwpx 짝이 없어 `hwp5build_test.go`에 테스트용 HWP 5.0 작성기(CFB + 미니 스트림 + 레코드)를 만들고, `testdata/basic`, `tables`, `image`를 HWP 5.0으로 다시 써서 비교 (`TestHWP5MatchesHWPX`). 압축·비압축 모두 같은 모델. 실물 짝이 생기면 `testdata/real/`에 넣어 같은 방식으로 비교할 것

### v0.2와 함께 한 개선

- 글상자·도형 안의 글자를 두 형식 모두 읽음 (글자 없는 도형만 Unknown). 실물 순서도 문서의 미리보기 일치율 94% → 100%
- `hwpkit.Preview`, HWP 메타데이터, 연결선(`$col`) 이름
- 링크 스킴 허용 목록, Unknown 주석 문자 거르기, 링크의 `|`·괄호 이스케이프
- `Preview`도 패닉을 오류로 바꿈, CLI 출력 파일 Close 오류 확인, CLI 오류 접두어 중복 제거
- 리팩토링: 문단 마무리(`paraBlocks`)와 캡션(`captionRuns`)을 두 파서가 공유, CFB 체인 함수의 쓰지 않는 인자 제거, md의 그림 링크(`imageLink`)와 Unknown 주석 공유

## 14. 보안 리뷰 반영 (2026-11-29)

독립 리뷰(공격자 관점)에서 찾은 문제와 조치. 각 항목은 `security_test.go`의 회귀 테스트가 고치기 전 코드에서 실패하고 고친 뒤 통과하는 것을 확인함.

| 심각도 | 문제 | 재현 (고치기 전) | 조치 |
|---|---|---|---|
| 높음 | 같은 서식 런을 `+=`로 합쳐 제곱 시간. 메타데이터·링크 명령·수식도 같음 | `<hp:t>` 8만 개(5KB zip)에 2초 | 런을 모았다가 문단 끝에 `strings.Builder`로 한 번 합침 (`mergeRuns`) |
| 높음 | CFB 디렉터리·미니 FAT·미니 스트림 읽기가 예산 밖. 자기 자신을 가리키는 FAT로 체인마다 최대 512MB | 532KB 파일이 2,679MB 할당 | 섹터 읽기를 모두 예산에서 차감, 같은 섹터를 다시 만나면 중단 |
| 높음 | 먼 주소에 셀 하나인 표가 격자 100만 칸. GFM 모드는 병합 셀을 칸마다 다시 렌더링 | 552바이트 zip이 3.7GB 할당, GFM 1.2GB 출력 | 격자는 셀 넓이 합의 2배 이하, 출력 한 번에 2^22칸, GFM 반복 크기 상한, 병합 셀 한 번만 렌더링 |
| 중간 | `\r`이 코드 스팬을 끝내고 HTML 블록 시작 (Markdown 뷰어 XSS) | 수식 `x&#13;&#13;<div>…` | 파서에서 `\r`→`\n`, 코드 스팬은 모든 줄 끝을 빈칸으로, 목록·7수준 문단에도 줄 첫머리 이스케이프 |
| 중간 | `Image.Open`마다 새 512MB 예산. 이름만 다른 항목 여러 개로 디스크 채우기. 저장 시 기존 파일 덮어쓰기 | 같은 크기 그림 두 개가 한도 10KB에서 모두 읽힘 | 문서마다 그림 예산 하나 공유(원자적), `O_EXCL`로 생성하고 이름이 있으면 다음 번호 |
| 잠재 | `javascript&colon;`처럼 엔티티로 쓴 스킴은 스킴 검사를 지나감 (지금은 `;`에서 잘려 무해) | - | Markdown 링크 주소의 `&`를 `&amp;`로 써서 렌더러가 스킴으로 풀지 못하게 함 |

### 성능 (실측, 2026-11-29)

- 글자가 많은 HWPX 3.6MB(Markdown 1MB 출력): 0.28초
- 그림이 대부분인 HWP 6.6MB(Markdown 18KB): 0.02초 (캐시가 빈 첫 실행 0.36초)

리뷰가 괜찮다고 본 곳: HWP5 레코드 트리 처리(O(n·깊이)), 제어 문자 폭과 범위, CFB 범위 검사, 요약 정보 정수 연산, Preview 상한, 경로 처리.

## 15. 전체 검토 반영 (2026-11-29)

독립 정확성 리뷰(pandoc GFM으로 출력 확인)에서 나온 항목과 조치. 각 항목의 테스트가 고치기 전 코드에서 실패하고 고친 뒤 통과하는 것을 확인함.

| 항목 | 문제 | 조치 |
|---|---|---|
| 강조와 문장부호 | `**(주의)**다음`, `다음**「법」**`은 CommonMark에서 강조가 안 됨 (한국 문서에 흔함) | 가장자리 문장부호가 글자와 맞닿을 때만 `<strong>` 등으로 출력. 실물 문서에서 2곳 |
| 붙은 강조 런 | `**굵게****<u>밑줄</u>**` | 서로 붙은 강조 런은 HTML 태그 |
| HTML 표 안 각주 | `<sup>1</sup>`만 있고 정의가 사라지며 번호가 어긋남 | 표 안에서는 `<sup>[k]</sup>`, 각주 본문은 표 바로 뒤에 `\[k\]`로 |
| `!` 뒤 링크 | `주의![여기](…)`가 그림이 됨 | 링크 앞의 `!`를 `\!`로 |
| `&` | `&copy;`가 ©로 바뀜 | `\&`로 이스케이프 |
| 각주 안 목록 | 본문 목록 깊이가 각주로 넘어가 코드 블록이 됨 | 각주마다 목록 깊이 초기화 |
| 제목 끝 `#` | `## 번호 #`에서 `#`이 사라짐 | 끝의 `#`을 `\#`로 |
| 덮인 행 | 위의 행 병합이 전부 덮은 행을 HWP 5.0이 버려 아래 행이 밀림 | 두 파서 모두 행 주소로 행을 묶고(규칙 7), 덮인 빈 행은 남김. 덮이지 않은 빈 주소는 남기지 않아 셀 하나로 수만 행을 만들 수 없음 |
| 중첩 필드와 링크 | 링크 안의 누름틀이 끝나면 링크도 끝남 | HWPX는 `beginIDRef`로, HWP 5.0은 필드 스택으로 짝을 맞춤 |
| CLI 사용법 오류 | `--tables` 값이 틀려도 `-o` 파일을 먼저 비움 | 옵션을 모두 검사한 뒤 출력 파일을 만듦 |
| CLI 그림 링크 | 링크가 작업 폴더 기준이라 `-o out/a.md`에서 깨짐 | `-o` 파일 위치 기준 상대 경로 |
| 작은 계약 | `Meta.Format` 주석, CLI 패키지 주석, 읽을 수 없는 FileHeader가 `ErrNotHWP`, `Image.Open` 오류 미포장 | 주석 수정, FileHeader가 있는데 못 읽으면 `ErrMalformed`, 그림 열기 오류를 `ErrMalformed`로 |
| 정리 | 셀마다 Replacer 생성, 매번 정규식 컴파일, 필드 하나짜리 구조체 | 패키지 변수로, `styles`는 `map[string]int` |

리뷰가 맞다고 본 곳: 런 병합, 제어 문자 폭과 글자 모양 위치, CHAR_SHAPE·PARA_SHAPE 비트, 중첩 문단의 링크 복원, 제목·목록 판정, 본문 목록 깊이, GFM/HTML 표 선택, 코드 스팬, 오류 포장, 자원 닫기.

### 한컴 고지

한컴 규격 revision 1.3의 저작권 조항을 원문으로 확인함: 결과물의 "사용자 인터페이스, 매뉴얼, 도움말 및 소스에 모두" 고지 문구를 기재해야 함. CLI 도움말, README 두 개, 패키지 문서(`model.go`, `cmd/hwpkit`), `NOTICE`에 기재. 규격의 "한" 자리는 PDF에서 로고 글자라 다른 오픈소스와 같이 "한/글"로 표기.
