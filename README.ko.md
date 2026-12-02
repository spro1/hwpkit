<div align="center">

# hwpkit

**HWP·HWPX 문서를 순수 Go로 읽어 구조가 살아 있는 Markdown, JSON, 평문으로 바꿉니다.**

[![CI](https://github.com/spro1/hwpkit/actions/workflows/ci.yml/badge.svg)](https://github.com/spro1/hwpkit/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/spro1/hwpkit.svg)](https://pkg.go.dev/github.com/spro1/hwpkit)
[![Go](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![Dependencies](https://img.shields.io/badge/dependencies-0-brightgreen)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

[English](README.md) · 한국어

</div>

공공기관과 금융권 문서는 여전히 HWP(`.hwp`)와 HWPX(`.hwpx`)로 오갑니다. 이 문서를 LLM, 검색 색인, RAG 파이프라인에 넣으려면 글자만 뽑은 덤프가 아니라 **제목, 표, 각주**가 살아 있는 텍스트가 필요합니다. hwpkit은 두 형식을 하나의 문서 모델로 읽어 GitHub 방식 Markdown, 출처 위치가 붙은 JSON, 평문으로 내보냅니다. 단일 바이너리이고 cgo, 외부 변환기, 한컴오피스 설치, 네트워크가 모두 필요 없어서 폐쇄망 서버에서도 쓸 수 있습니다.

```console
$ hwpkit md report.hwp -o report.md --assets ./img
```

## 목차

- [특징](#특징)
- [왜 hwpkit인가](#왜-hwpkit인가)
- [설치](#설치)
- [빠르게 시작하기](#빠르게-시작하기)
- [출력 예시](#출력-예시)
- [지원 범위](#지원-범위)
- [안전성](#안전성)
- [성능](#성능)
- [로드맵](#로드맵)
- [문서](#문서)
- [기여하기](#기여하기)
- [라이선스](#라이선스)

## 특징

- **두 형식, 하나의 모델.** HWP 5.0(OLE/CFB 바이너리)과 HWPX(OWPML zip)를 읽습니다. 형식은 확장자가 아니라 파일 시그니처로 판별합니다. 같은 내용을 어느 형식으로 저장해도 같은 모델이 나오는지 테스트로 확인합니다.
- **글자만이 아니라 구조까지.** 개요 제목, 번호·글머리표 목록, 굵게·기울임·밑줄·취소선, 병합·중첩 셀이 있는 표, 그림, 각주·미주, 머리말·꼬리말, 수식, 하이퍼링크, 글상자와 도형 안의 글자.
- **제대로 렌더링되는 Markdown.** 가능하면 GFM 표, 셀이 병합되면 HTML 표로 냅니다. 이스케이프는 실제 한국 문서에 맞췄습니다. `□ ○ ※` 글머리, 굵은 글씨 옆의 `「법」` 괄호, 목록이 되면 안 되는 `2026. 8.` 같은 날짜.
- **RAG에 맞는 JSON.** 본문 블록마다 `s0/b12`(0번 구역, 12번째 블록) 같은 출처 id가 붙습니다.
- **조용히 버리지 않음.** 해석하지 못한 컨트롤은 `Unknown` 블록(`<!-- hwpkit: unsupported control 'rect' -->`)으로 남겨, 무엇이 빠졌는지 알 수 있습니다.
- **신뢰할 수 없는 파일 전제.** 크기·압축 해제·중첩 깊이 상한, 순환에 안전한 컨테이너 파싱, 패닉 없는 공개 API, CI에서 퍼징.
- **의존성 0.** Go 표준 라이브러리만 씁니다. CFB(OLE2) 리더도 직접 구현했습니다.

## 왜 hwpkit인가

2026년 11월 기준으로 Go에서 HWP를 읽는 선택지는 이렇습니다.

| | 언어 | 출력 | 구조 모델 | Go에서 cgo·외부 프로세스 없이 사용 |
|---|---|---|:-:|:-:|
| **hwpkit** | Go | Markdown, JSON, 평문 | ✅ | ✅ |
| [hanpama/hwp](https://pkg.go.dev/github.com/hanpama/hwp) | Go | 평문 (표는 ASCII 테두리) | ❌ | ✅ |
| hwpforge, unhwp, hwp2md, openhwp | Rust | Markdown 등 | ✅ | ❌ |
| python-hwpx, openhanji | Python | HWPX 변환 | ✅ | ❌ |
| @ssabrojs/hwpxjs | TypeScript | Markdown, HTML | ✅ | ❌ |

hwpkit은 읽기 전용으로 설계했습니다. HWPX를 *만들어야* 한다면 위의 Rust 프로젝트들이 훨씬 깊게 다룹니다.

## 설치

CLI:

```console
$ go install github.com/spro1/hwpkit/cmd/hwpkit@latest
```

또는 [Releases](https://github.com/spro1/hwpkit/releases/latest)에서 macOS, Linux, Windows용 바이너리를 받는다.

라이브러리:

```console
$ go get github.com/spro1/hwpkit
```

Go 1.23 이상이 필요합니다.

## 빠르게 시작하기

### CLI

```console
$ hwpkit md report.hwp -o report.md --assets ./img   # Markdown, 그림은 옆 폴더에 저장
$ hwpkit md report.hwpx --tables gfm                  # 병합 셀이 있어도 GFM 표로
$ hwpkit json report.hwpx > report.json               # 출처 id가 붙은 문서 모델
$ hwpkit text report.hwp                              # 평문, 표는 탭 구분
$ hwpkit info report.hwp
format: HWP 5.1.0.1
title: 업무 절차서
sections: 1  paragraphs: 478  tables: 62  images: 53
```

| 명령 | 옵션 |
|---|---|
| `md` | `-o 출력`, `--assets 폴더`(그림 링크는 `-o` 파일 기준), `--tables auto\|gfm`, `--header-footer` |
| `json`, `text` | `-o 출력` |
| `info` | |

종료 코드: `0` 성공, `1` 문서를 읽거나 쓰지 못함, `2` 사용법 오류.

### 라이브러리

```go
package main

import (
	"errors"
	"log"
	"os"

	"github.com/spro1/hwpkit"
	"github.com/spro1/hwpkit/md"
)

func main() {
	doc, err := hwpkit.OpenFile("report.hwp") // .hwp, .hwpx 모두. 시그니처로 판별
	if errors.Is(err, hwpkit.ErrEncrypted) {
		log.Fatal("암호가 걸렸거나 배포용 문서")
	}
	if err != nil {
		log.Fatal(err)
	}
	if err := md.Render(os.Stdout, doc, md.Options{AssetDir: "img"}); err != nil {
		log.Fatal(err)
	}
}
```

모델을 직접 돌 수도 있습니다.

```go
for _, b := range doc.Blocks() {
	switch v := b.(type) {
	case *hwpkit.Paragraph: // v.Level(0 본문, 1~7 개요), v.List, v.Text(), v.Runs
	case *hwpkit.Table:     // v.Rows, Cell.RowSpan / ColSpan, Cell.Blocks (표 중첩 가능)
	case *hwpkit.Image:     // v.Name, v.MediaType, v.Open()
	case *hwpkit.Equation:  // v.Script, 한글 수식 스크립트 원문
	case *hwpkit.Unknown:   // 해석하지 않은 컨트롤의 v.CtrlID
	}
}
```

| API | 용도 |
|---|---|
| `Open(r io.ReaderAt, size int64, opts...)`, `OpenFile(path, opts...)` | 문서 읽기 |
| `WithLimits(hwpkit.Limits{...})` | 크기·압축 해제·깊이 상한 조이기 |
| `doc.Meta` | `Format`(`HWP`/`HWPX`), `Version`, `Title`, `Author`, `Created` |
| `json.Marshal(doc)` | 블록마다 `type`, 본문 블록마다 `id`가 있는 JSON |
| `doc.WriteText(w)` | 평문 |
| `Preview(r, size)` | 한글이 저장한 미리보기 텍스트. 즉시 나오지만 앞부분만 |
| `ErrNotHWP`, `ErrUnsupportedVersion`, `ErrEncrypted`, `ErrLimit`, `ErrMalformed` | `errors.Is`로 확인하는 오류 |

## 출력 예시

제목, 각주, 굵은 글자, 링크, 캡션이 있는 표는 이렇게 나옵니다.

```markdown
# 추진 배경

각주가 달린 문장[^1]과 **굵은 글자**, [링크](https://example.com/a%20b).

| **항목** | **값** |
| --- | --- |
| a\|b | 첫째<br>둘째 |

표 1. 캡션

[^1]: 각주 내용
```

세로 병합, 가로 병합, 셀 안의 표가 있는 표는 GFM으로 표현할 수 없어 HTML로 씁니다.

```html
<table>
<tr><td rowspan="2">세로 병합</td><td colspan="2"><b>가로 병합 &amp; 굵게</b></td></tr>
<tr><td>B</td><td><table><tr><td>안1</td><td>안2</td></tr></table></td></tr>
</table>
```

JSON은 구조를 모두 담고, 본문 블록마다 출처 id가 붙습니다.

```json
{"type": "table", "id": "s0/b1", "rows": [[
  {"row": 0, "col": 0, "rowSpan": 1, "colSpan": 1,
   "blocks": [{"type": "paragraph", "runs": [{"text": "항목", "bold": true}]}]},
  ...
]]}
```

## 지원 범위

| 기능 | HWP 5.0 | HWPX | 비고 |
|---|:-:|:-:|---|
| 문단과 글자 서식 | ✅ | ✅ | 굵게, 기울임, 밑줄, 취소선, 위·아래 첨자 |
| 제목 | ✅ | ✅ | 개요 수준, 없으면 스타일 이름(`개요 N`, `Outline N`, `Heading N`) |
| 번호·글머리표 목록 | ✅ | ✅ | 깊이 유지. 자동 번호는 파일에 글자로 없음 |
| 표, 병합 셀, 중첩 표 | ✅ | ✅ | GFM, 병합 시 HTML |
| 그림 | ✅ | ✅ | `--assets`로 저장, `Image.Open`으로 원본 바이트 |
| 각주·미주 | ✅ | ✅ | `[^n]` |
| 머리말·꼬리말 | ✅ | ✅ | `--header-footer` |
| 수식 | ✅ | ✅ | 스크립트 원문 |
| 하이퍼링크 | ✅ | ✅ | 안전한 스킴만 |
| 글상자·묶음 도형 안의 글자 | ✅ | ✅ | |
| 메타데이터(제목, 작성자, 생성일) | ✅ | ✅ | |
| 암호가 걸린 문서 | ❌ | ❌ | `ErrEncrypted` |
| 배포용(보기 전용) 문서 | 🔜 | – | v0.3 예정 |
| HWP 3.x 이하, HWPML(`.hml`) | ❌ | – | `ErrUnsupportedVersion` |
| 변경 추적, 메모, 글맵시 | ❌ | ❌ | |
| 문서 쓰기 | ❌ | ❌ | 범위 밖 |

<details>
<summary><b>Markdown 출력 규칙</b></summary>

| 요소 | Markdown |
|---|---|
| 개요 수준 1~6 / 7 | `#`~`######` / 굵은 문단 |
| 번호·글머리표 문단 | `1.` / `-`, 깊이만큼 들여쓰기 |
| 굵게·기울임·취소선 | `**`·`*`·`~~`. 가장자리 문장부호가 글자와 맞닿으면 `<strong>`·`<em>`·`<del>` (`<strong>「법」</strong>에`) |
| 병합 없는 표 | GFM 표 |
| 병합 또는 셀 안의 표·그림 | HTML `<table>`, `--tables gfm`이면 값을 반복한 GFM |
| 그림 | `--assets` 있으면 `![](경로)`, 없으면 `[이미지: 이름]` |
| 각주·미주 | `[^n]`과 문서 끝 정의. HTML 표 안에서는 `<sup>[k]</sup>`, 각주는 표 바로 뒤에 |
| 수식 | 코드 스팬에 원문 |
| 머리말·꼬리말 | `--header-footer`가 없으면 생략 |
| 글자 없는 도형, 기타 컨트롤 | `<!-- hwpkit: unsupported control 'rect' -->` |
| 링크 | `http`, `https`, `mailto`, `ftp`, 상대 경로만. 다른 스킴은 링크를 버리고 글자만 |

</details>

<details>
<summary><b>알려진 한계</b></summary>

- 제목 수준은 추정입니다. 개요 스타일을 다른 용도로 바꿔 쓴 문서에서는 틀릴 수 있습니다.
- 자동 번호는 파일에 글자로 들어 있지 않아, 번호 문단은 `1.` 목록으로 나옵니다.
- 본문 줄 앞의 들여쓰기는 Markdown에서 코드 블록이 되지 않도록 지웁니다. JSON과 평문에는 남습니다.
- 하이퍼링크 명령 형식과 HWP 5.0 표 캡션의 위치는 아직 실물 파일로 확인하지 못했습니다.
- 누름틀 같은 필드는 안의 글자만 남깁니다.
- `Image.Name`은 형식마다 다릅니다(HWPX `image1.png`, HWP `BIN0001.png`).

</details>

## 안전성

hwpkit은 직접 만들지 않은 파일을 여는 용도를 전제로 합니다.

- 입력 크기, 압축 해제 총량(기본 512MB), 중첩 깊이(32)에 상한이 있고, 넘으면 `ErrLimit`입니다. 한 문서의 그림 읽기는 예산 하나를 함께 씁니다.
- CFB 섹터 체인의 순환, 범위 밖 섹터, 크기 조작은 `ErrMalformed`입니다.
- `Open`과 `Preview` 안의 패닉은 `ErrMalformed`로 바뀝니다.
- 저장하는 그림 이름은 정규화하고, `--assets` 밖에는 쓰지 않으며, 기존 파일을 덮어쓰지 않습니다.
- Markdown 출력은 위험한 링크 스킴을 버리고, HTML 주석·표 셀·코드 스팬을 이스케이프하고, 격자를 폭증시키는 표를 거부합니다.
- CI에서 `FuzzOpen`으로 두 형식을 퍼징합니다. 공격자 관점 리뷰에서 찾은 문제는 [`security_test.go`](security_test.go)의 회귀 테스트로 고정했습니다.

## 성능

Apple Silicon에서 실물 문서로 잰 값입니다.

| 문서 | 크기 | 출력 | 시간 |
|---|---|---|---|
| 글자가 많은 HWPX (문단 2.4만, 표 499) | 3.6MB | Markdown 1MB | 0.28초 |
| 그림이 많은 HWP (그림 53) | 6.6MB | Markdown 18KB | 0.02초 |

## 로드맵

- [x] v0.1: HWPX, 문서 모델, Markdown·JSON·평문, CLI
- [x] v0.2: HWP 5.0, HWPX와 모델 일치, 퍼징
- [ ] v0.3: 배포용 문서, 공문서 글머리(`□ ○ -`)를 목록 깊이로, 성능 손질
- [ ] 이후: 필드·누름틀, 변경 추적, RAG용 청크 분할 도우미

## 문서

- [아키텍처](docs/architecture.ko.md): 패키지 구성, 데이터 흐름, 두 파서의 동작, 안전 설계, 테스트
- [설계 문서](docs/design.ko.md): 목표, 비목표, 경쟁 확인, 단계
- [구현 기록](docs/implementation.ko.md): 실물 파일로 확인한 규격 값, 결정과 변경 이력, 리뷰 결과

## 기여하기

작은 샘플 문서가 딸린 버그 제보가 가장 큰 도움이 됩니다. 직접 만든 문서만 공유해 주세요. 공공기관 문서는 라이선스가 제각각입니다.

```console
$ go test ./...                                           # 단위·골든·형식 일치 테스트
$ go test -update .                                       # testdata/*/want.* 골든 갱신
$ HWPKIT_REAL="$HOME/docs/*.hwp*" go test -run TestReal .  # 내 문서로: 열기, 출력, 한글 미리보기와 대조
$ go test -run '^$' -fuzz FuzzOpen -fuzztime 60s .        # 두 형식 퍼징
```

HWP 5.0 테스트 파일은 [`hwp5build_test.go`](hwp5build_test.go)의 테스트용 작성기로 코드에서 만듭니다. `TestHWP5MatchesHWPX`가 두 형식이 같은 모델을 내는지 확인합니다. 변경을 보내기 전에 `gofmt`, `go vet ./...`, 테스트를 돌려 주세요.

## 라이선스

[MIT](LICENSE). 재배포할 때 [NOTICE](NOTICE)의 한컴 고지를 유지해야 합니다.

### 고지

본 제품은 한글과컴퓨터의 한/글 문서 파일(.hwp) 공개 문서를 참고하여 개발하였습니다.

한컴 공개 규격("한글 문서 파일 구조 5.0", revision 1.3)은 이 문구를 제품의 사용자 인터페이스, 매뉴얼, 도움말, 소스에 모두 기재하도록 요구합니다. hwpkit은 이 README와 README.md, `hwpkit` CLI 도움말, 패키지 문서, [NOTICE](NOTICE)에 기재합니다. 규격 문서 자체는 저장소에 포함하지 않습니다.

### 감사의 말

- HWP 5.0 파일 형식을 공개한 한글과컴퓨터, 그리고 HWPX의 바탕인 OWPML 표준(KS X 6101).
- [hwplib](https://github.com/neolord0/hwplib), [hwp-rs](https://github.com/hahnlee/hwp-rs), [hanpama/hwp](https://pkg.go.dev/github.com/hanpama/hwp)를 비롯한 위의 프로젝트들. 이 형식을 어디까지 믿고 읽을 수 있는지 먼저 보여 주었습니다.
