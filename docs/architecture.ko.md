# hwpkit 아키텍처

[English](architecture.md) | 한국어

hwpkit의 구성을 설명합니다: 패키지, 파일이 바이트에서 출력까지 흐르는 경로, 형식별 파서의 동작, 안전 검사가 있는 자리. 목표와 단계는 [design.ko.md](design.ko.md), 실물 파일로 확인한 규격 값은 [implementation.ko.md](implementation.ko.md)를 보세요.

## 1. 개요

```mermaid
flowchart LR
    F[파일 바이트<br/>io.ReaderAt] --> D{시그니처}
    D -->|PK\x03\x04| X[HWPX 파서<br/>zip + XML 토큰]
    D -->|D0 CF 11 E0| H[HWP 5.0 파서<br/>CFB + 레코드]
    D -->|HWP Document File| E1[ErrUnsupportedVersion]
    D -->|그 외| E2[ErrNotHWP]
    X --> M[(문서 모델)]
    H --> M
    M --> MD[md.Render<br/>Markdown]
    M --> J[MarshalJSON<br/>JSON]
    M --> T[WriteText<br/>평문]
```

두 파서는 같은 `Document` 모델을 만듭니다. 출력기는 모델만 보고 파일 형식은 모릅니다. 출력기를 고치면 두 형식에 함께 적용되고, 파서를 고쳐도 출력기는 건드리지 않습니다.

## 2. 패키지와 파일

| 경로 | 역할 |
|---|---|
| `model.go` | 문서 모델(`Document`, `Section`, `Block` 타입들, `Run`, `Note`), 평문 출력, 두 파서가 함께 쓰는 문단 처리 |
| `open.go` | `Open`, `OpenFile`, 시그니처 판별, `Limits`, 오류, 패닉 복구, 압축 해제 예산(`budget`) |
| `json.go` | 모델의 `MarshalJSON`, 위치 id |
| `preview.go` | `Preview`: 한글이 저장한 미리보기 텍스트(`PrvText`) |
| `hwpx_pkg.go` | HWPX 패키지: zip 항목, `content.hpf` 매니페스트와 spine, `version.xml`, 그림 조회 |
| `hwpx_header.go` | `header.xml`: 글자 모양, 문단 모양, 스타일 → 공통 `header` 구조 |
| `hwpx_section.go` | `sectionN.xml`: XML 토큰 스트림 위의 재귀 하강 |
| `cfb.go` | 읽기 전용 CFB(OLE2) 리더: FAT, DIFAT, 미니 스트림, 디렉터리 트리 |
| `hwp5.go` | HWP 5.0 `FileHeader`, 스트림 압축 해제, 레코드 분리, `DocInfo` → 공통 `header`, BinData |
| `hwp5_body.go` | `BodyText/SectionN` 레코드 트리 → 블록. 제어 문자와 컨트롤 |
| `hwp5_summary.go` | `\x05HwpSummaryInformation` 속성 집합에서 제목·작성자·생성일 |
| `md/` | Markdown 출력(`md.go`), GFM 또는 HTML 표(`table.go`) |
| `cmd/hwpkit/` | CLI: `md`, `json`, `text`, `info` |

파서는 `internal/` 패키지가 아니라 루트 패키지 안의 파일 묶음(`hwpx_*.go`, `hwp5*.go`)입니다. 파서가 루트의 모델 타입을 만들고 루트가 파서를 부르기 때문에, 패키지를 나누면 import 순환이 생깁니다.

## 3. 문서 모델

```mermaid
classDiagram
    Document "1" --> "*" Section
    Section --> "*" Block : Header, Footer, Body
    Block <|-- Paragraph
    Block <|-- Table
    Block <|-- Image
    Block <|-- Equation
    Block <|-- Unknown
    Paragraph --> "*" Run
    Run --> "0..1" Note
    Note --> "*" Block
    Table --> "*" Cell : Rows
    Cell --> "*" Block
    class Paragraph { Level int; List *ListInfo }
    class Run { Text; Bold Italic Underline Strike Sup Sub; Link }
    class Cell { Row Col RowSpan ColSpan }
    class Image { Name MediaType Alt; Open() }
```

블록은 중첩됩니다. 셀과 각주가 블록을 담으므로 표 안에 표가 들어갈 수 있습니다. `Unknown`은 해석하지 않은 컨트롤을 기록합니다. 조용히 버리면 문서 일부가 사라졌다는 것을 알 수 없기 때문입니다.

### 정규화 규칙

같은 문서를 어느 형식으로 저장해도 같은 모델이 나오도록 두 파서가 같은 규칙을 따릅니다 (`TestHWP5MatchesHWPX`로 확인).

1. 표, 그림, 수식은 두 형식 모두 문단 안에 박혀 있습니다. 모델에서는 그 문단 **뒤에 오는 형제 블록**입니다.
2. 글자도 각주도 없이 개체만 담은 문단은 버립니다. 진짜 빈 문단은 남깁니다.
3. 서식이 같은 이웃 런은 합칩니다.
4. 줄 바꿈은 `\n`(글자 안의 `\r`, `\r\n`도), 탭은 `\t`, 묶음 빈칸과 고정폭 빈칸은 일반 빈칸입니다.
5. 자동 번호는 만들어 넣지 않습니다.
6. 해석하지 않은 개체는 HWPX 요소 이름(`rect`, `container` 등)으로 `Unknown`이 됩니다. HWP 5.0의 도형 id도 같은 이름으로 바꿉니다.
7. 표의 행은 행 주소로 묶습니다(`rowsByAddress`). 자기 셀이 없는 행은 위에서 내려온 행 병합이 덮을 때만 빈 행으로 남깁니다.

1~4번은 `model.go`에 한 번만 구현하고 두 파서가 부릅니다. `addRun`은 런을 모으기만 하고, `paraBlocks`가 `mergeRuns`로 합치고(`strings.Builder` 한 번이라 런이 아주 많아도 선형 시간) 줄 끝을 정리하고 개체만 담은 문단을 버립니다.

### 공통 스타일 정보

제목 수준과 목록 판정에는 글자 모양, 문단 모양, 스타일이 필요합니다. HWPX는 `header.xml`에서, HWP 5.0은 `DocInfo` 레코드에서 읽어 같은 `header` 구조(id 기준)를 채우고, `header.paragraph(문단 모양 id, 스타일 id)`가 `Level`과 `List`를 정합니다.

1. 문단 모양의 머리가 개요이면 개요 수준 + 1
2. 아니면 스타일 이름이 `개요 N`, `Outline N`, `Heading N`(또는 `제목`/`Title`)이면 그 수준
3. 아니면 번호·글머리표 머리이면 `List{Ordered, Depth}`

## 4. HWPX 파서

```mermaid
flowchart TD
    Z[archive/zip] --> MT[mimetype / content.hpf<br/>HWPX인가?]
    MT --> ENC[META-INF/manifest.xml<br/>encryption-data → ErrEncrypted]
    ENC --> HPF[content.hpf<br/>메타데이터, 매니페스트 id→href, spine]
    HPF --> HD[header.xml → header]
    HPF --> S[spine 순서의 sectionN.xml]
    S --> P[secParser: p → run → t / tbl / pic / equation / ctrl / 도형]
```

- zip 항목은 모두 실제로 풀린 바이트를 세는 `budgetReader`를 거칩니다. zip 헤더의 크기 값은 믿지 않습니다.
- XML은 구조체로 언마샬하지 않고 `encoding/xml` 토큰으로 읽습니다. 큰 섹션도 가볍고, 모르는 요소는 `Decoder.Skip`으로 건너뜁니다.
- 요소는 로컬 이름으로만 비교합니다. 네임스페이스 URI가 규격 판(2011, 2016)마다 다릅니다.
- `secParser`는 요소마다 함수 하나인 재귀 하강입니다(`para`, `run`, `text`, `ctrl`, `table`, `row`, `picture`, `equation`, `drawing`, `subLists`). 재귀할 수 있는 함수는 모두 깊이를 받아 `Limits.MaxDepth`와 비교합니다.
- 하이퍼링크는 `fieldBegin type="HYPERLINK"` … `fieldEnd` 쌍이고, 그 사이의 런에 URL이 붙습니다.

## 5. HWP 5.0 파서

```mermaid
flowchart TD
    C[cfb.go<br/>헤더, FAT, DIFAT, 디렉터리, 미니 스트림] --> FH[FileHeader<br/>버전, 압축·암호·배포용 비트]
    FH --> DI[DocInfo 스트림<br/>압축 해제 → 레코드 → header, BinData 목록]
    FH --> SM[HwpSummaryInformation → Meta]
    FH --> BT[BodyText/SectionN<br/>압축 해제 → 레코드]
    BT --> TR[h5Section: 레벨 기준 레코드 트리]
    TR --> PT[PARA_TEXT 해석<br/>제어 문자 ↔ CTRL_HEADER]
```

### CFB 컨테이너

`cfb.go`는 512바이트 헤더를 읽고, 헤더와 DIFAT 체인에서 FAT 섹터를 모으고, 디렉터리와 미니 FAT 체인을 읽은 뒤, 디렉터리의 레드블랙 형제 트리를 반복문으로 돌아 `경로 → 항목` 표(`BodyText/Section0`, `BinData/BIN0001.png`)를 만듭니다. 기준값(4096바이트)보다 작은 스트림은 미니 스트림에서 읽습니다. 체인은 표의 항목 수만큼만 따라가고(순환 감지), 섹터 번호는 모두 파일 크기와 대조합니다.

### 레코드

스트림은 32비트 헤더(태그 10비트, 레벨 10비트, 크기 12비트. `0xFFF`이면 뒤의 32비트가 크기)를 가진 레코드의 나열입니다. 어떤 레코드의 하위 트리는 뒤따르는 레코드 중 레벨이 더 큰 것 전부이고, `h5Section.end(i)`가 그 끝을 찾습니다.

```
PARA_HEADER (레벨 n)
├─ PARA_TEXT, PARA_CHAR_SHAPE, PARA_LINE_SEG  (n+1)
└─ CTRL_HEADER "tbl "                          (n+1)
   ├─ TABLE                                    (n+2)
   ├─ LIST_HEADER 셀 (열, 행, 병합)            (n+2)
   ├─ PARA_HEADER …   ← 셀 문단은 LIST_HEADER와 같은 레벨
   └─ LIST_HEADER 셀 …
```

각주·미주·머리말·꼬리말(`fn  `, `en  `, `head`, `foot`)과 도형 안 글상자(`gso ` → `SHAPE_COMPONENT` → `LIST_HEADER`)도 "리스트 헤더 뒤에 문단" 모양이라 `h5Section.list` 하나로 처리합니다. 문단이 리스트 헤더와 같은 레벨이든 한 단계 아래든 받습니다.

### 문단 텍스트

`PARA_TEXT`는 UTF-16LE입니다. 32 미만의 코드는 제어 문자입니다.

| 폭 | 코드 | 의미 |
|---|---|---|
| 1 | 0, 10, 13, 24~31 | 문자 제어: 줄 바꿈, 문단 끝, 하이픈, 특수 빈칸 |
| 8 | 4~9, 19, 20 | 인라인 제어: 필드 끝(4), 탭(9) |
| 8 | 1~3, 11, 12, 14~18, 21~23 | 확장 제어: *n*번째 확장 제어가 그 문단의 *n*번째 `CTRL_HEADER` |

글자 모양 위치(`PARA_CHAR_SHAPE`)는 코드 단위로 세므로, 8칸짜리 제어는 위치를 8 늘려야 뒤의 런이 밀리지 않습니다. 해석기는 런마다 코드 단위를 모으고, 서식이나 열린 링크가 바뀌면 내보냅니다.

## 6. 출력기

- **Markdown** (`md/`): 제목, 목록(깊이는 한 번에 한 단계까지만 늘려 들여쓴 코드 블록이 되지 않게 함), 구분자 바깥에 빈칸을 두는 인라인 서식(가장자리의 문장부호가 글자와 맞닿거나 강조 런끼리 붙어 CommonMark가 강조로 보지 않는 경우에는 `*` 대신 `<strong>`/`<em>`/`<del>`), HTML 표 안의 각주는 표 바로 뒤에 `\[k\]`로 나열, 줄 첫머리와 본문의 Markdown 문법 이스케이프, 나온 순서대로 번호를 매겨 끝에 정의하는 각주, 이름마다 한 번 저장하는 그림. 표는 병합이 없고 셀에 문단만 있으면 GFM, 아니면 HTML(`TablesGFM`이면 값을 반복한 GFM 격자)입니다.
- **JSON** (`json.go`): `type` 판별자가 있는 모델. 본문 블록에는 출처 위치로 쓸 `id` `s<섹션>/b<순번>`이 붙습니다 (예: RAG 인용).
- **평문** (`model.go`): 문단마다 한 줄, 표는 행마다 한 줄에 셀을 탭으로 구분.

## 7. 안전 설계

| 위협 | 처리하는 곳 |
|---|---|
| zip 폭탄, deflate 폭탄 | 문서마다 파싱용 원자적 `budget` 하나. 풀린 바이트와 CFB 섹터 읽기를 모두 차감. 그림 `Image.Open`은 문서마다 공유하는 별도 예산 |
| 크기·개수 조작 | 레코드 크기와 남은 바이트 대조(`parseRecords`), FAT 개수와 섹터 번호를 파일 크기와 대조(`cfb.go`) |
| 섹터 체인 순환 | 같은 섹터를 다시 만나면 중단, 디렉터리 트리는 방문 표시 |
| 깊은 중첩 | 재귀하는 파서 함수마다 깊이 인자, `Limits.MaxDepth` |
| 제곱 시간 | 런은 모았다가 문단마다 한 번 `strings.Builder`로 합침. 파일에서 온 글자에 `+=`를 쓰지 않음 |
| 부풀리거나 성긴 표 | 표마다 격자 2^20칸 이하이면서 셀 넓이 합의 2배 이하, 출력 한 번에 2^22칸 이하, GFM 반복은 max(1MB, 표 글자의 4배) 이하, 병합 셀은 한 번만 렌더링 (`md/table.go`) |
| 패닉 | `Open`과 `Preview`에서 `recover`해 `ErrMalformed`로. 퍼징은 복구를 끄고 실행 |
| 경로 탈출, 덮어쓰기 | 그림 파일 이름을 `[A-Za-z0-9._-]`로 줄이고, 저장 경로가 자산 폴더 안인지 확인, `O_EXCL`로 생성(있는 파일은 바꾸지 않고 다음 빈 이름 사용) |
| 출력 주입 | 링크 스킴 허용 목록, Markdown 링크 주소의 `&`는 `&amp;`(렌더러가 엔티티를 풀기 때문), `\r`은 파서와 출력기에서 모두 `\n`으로, `Unknown` id 문자 거르기, HTML 표의 HTML 이스케이프, 내용에 맞춘 백틱 개수 |

## 8. 테스트

| 테스트 | 확인하는 것 |
|---|---|
| `TestGolden` | `testdata/`의 손으로 쓴 HWPX 트리를 메모리에서 zip으로 묶어 → `want.md`, `want.gfm.md`, `want.json`, `want.txt` |
| `TestHWP5MatchesHWPX` | 같은 픽스처를 `hwp5build_test.go`로 HWP 5.0으로 써서(압축·비압축) → 같은 모델 |
| `TestDetect`, `TestLimits`, `TestHWP5Errors`, `TestCFBCorruption`, `TestAssetNameCannotEscape` | 오류 경로와 상한 |
| `md` 패키지 테스트 | 링크 안전, 주석 이스케이프, Markdown 이스케이프(`&`, 링크 앞 `!`, 제목 끝 `#`), 문장부호 옆 강조, 목록 깊이(각주 안 포함), HTML 표 안 각주, 병합 폭증 시간 |
| `TestRowCoveredBySpans`, `TestFieldInsideLink` | 같은 내용을 두 형식으로: 병합이 덮은 빈 행, 링크 안의 누름틀 |
| CLI 테스트 | 모든 명령, 종료 코드, 사용법 오류에도 `-o` 파일 유지, 출력 파일 기준 그림 링크 |
| `security_test.go` | 리뷰에서 찾은 문제의 회귀 테스트: 잘게 쪼갠 런의 시간, CFB 자기 순환의 메모리, 성긴 표, 코드 스팬 안의 `\r`, 공유 그림 예산, 기존 자산 덮어쓰기 금지 |
| `TestReal` | 저장소 밖의 실물 문서(`HWPKIT_REAL`): 열기, 출력, 한글 미리보기 단어의 95% 이상이 모델에 있는지 |
| `FuzzOpen` | 두 형식 모두, `Preview`와 `Image.Open` 포함 |

## 9. 확장 방법

- **새 블록 종류**: `model.go`에 타입을 추가하고 두 파서에서 만든 뒤, `json.go`, `blockText`, `md`에서 처리합니다.
- **HWP 5.0의 새 컨트롤**: 4글자 id로 `h5Section.ctrl`에 case를 추가합니다. HWPX는 `secParser.run`이나 `ctrl`에 추가합니다.
- **새 출력 형식**: `md`처럼 `Document`를 도는 새 패키지를 만듭니다. 파서는 고칠 필요가 없습니다.
