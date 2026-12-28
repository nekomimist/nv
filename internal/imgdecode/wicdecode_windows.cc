//go:build windows && cgo && native_decode

#ifndef _WIN32_WINNT
#define _WIN32_WINNT 0x0602
#endif
#include "wicdecode.h"

#include <new>
#include <limits.h>
#include <stdint.h>
#include <windows.h>
#include <wincodec.h>

template <typename T>
static void release_if(T *ptr) {
	if (ptr != nullptr) {
		ptr->Release();
	}
}

namespace {

// WICBitmapInterpolationModeHighQualityCubic in the Windows SDK. Older
// MinGW headers only declare the enum values up to Fant.
constexpr auto high_quality_cubic = static_cast<WICBitmapInterpolationMode>(4);

// GUID_WICPixelFormat32bppPRGBA is declared by <wincodec.h> via DEFINE_GUID,
// which (without INITGUID, which this file does not define) expands to a
// plain `extern const GUID` declaration -- not a preprocessor macro. That
// means `#ifdef GUID_WICPixelFormat32bppPRGBA` cannot actually detect
// whether a given MinGW-w64 SDK declares it: the identifier is never a
// macro either way, so the guard would always take the same branch
// regardless of SDK version. To get a fallback that is truly independent
// of the installed header, this is a private copy of the documented,
// version-stable WIC constant (present since WIC's original Vista release)
// under a name that cannot collide with <wincodec.h>. It is used instead
// of the system symbol everywhere below, so this file builds identically
// against any MinGW-w64 SDK.
const GUID kWICPixelFormat32bppPRGBA = {
	0x3cc4a650, 0xa527, 0x4d37, {0xa9, 0x16, 0x31, 0x42, 0xc7, 0xeb, 0xed, 0xba}};

}  // namespace

void *nv_wic_begin_batch() {
	CO_MTA_USAGE_COOKIE cookie = nullptr;
	return SUCCEEDED(CoIncrementMTAUsage(&cookie)) ? cookie : nullptr;
}

void nv_wic_end_batch(void *cookie) {
	if (cookie)
		CoDecrementMTAUsage(static_cast<CO_MTA_USAGE_COOKIE>(cookie));
}

// A single COM apartment, stream and frame serve both the size query and
// the final copy. Go chooses the scale and supplies the destination.
struct nv_wic_source {
	HRESULT hr = E_FAIL;
	IWICImagingFactory *factory = nullptr;
	IWICStream *stream = nullptr;
	IWICBitmapDecoder *decoder = nullptr;
	IWICBitmapFrameDecode *frame = nullptr;
	IWICBitmapScaler *scaler = nullptr;
	IWICFormatConverter *converter = nullptr;
	bool co_uninit = false;
	bool premultiplied = false;
	UINT src_width = 0;
	UINT src_height = 0;
	bool jpeg = false;

	nv_wic_source(const unsigned char *data, size_t len) {
		hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
		co_uninit = SUCCEEDED(hr);
		if (hr == RPC_E_CHANGED_MODE) {
			hr = S_OK;
		}
		if (FAILED(hr)) {
			return;
		}

		hr = CoCreateInstance(CLSID_WICImagingFactory, nullptr, CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&factory));
		if (SUCCEEDED(hr)) {
			hr = factory->CreateStream(&stream);
		}
		if (SUCCEEDED(hr)) {
			hr = stream->InitializeFromMemory(const_cast<BYTE *>(reinterpret_cast<const BYTE *>(data)), static_cast<DWORD>(len));
		}
		if (SUCCEEDED(hr)) {
			hr = factory->CreateDecoderFromStream(stream, nullptr, WICDecodeMetadataCacheOnDemand, &decoder);
		}
		if (SUCCEEDED(hr)) {
			GUID container = {};
			if (SUCCEEDED(decoder->GetContainerFormat(&container))) {
				jpeg = IsEqualGUID(container, GUID_ContainerFormatJpeg) != FALSE;
			}
		}
		if (SUCCEEDED(hr)) {
			hr = decoder->GetFrame(0, &frame);
		}
		if (SUCCEEDED(hr)) {
			hr = frame->GetSize(&src_width, &src_height);
		}

		if (SUCCEEDED(hr) && (!src_width || !src_height || src_width > INT_MAX || src_height > INT_MAX))
			hr = E_INVALIDARG;
	}

	HRESULT scale(UINT width, UINT height, WICBitmapInterpolationMode mode) {
		HRESULT status = factory->CreateBitmapScaler(&scaler);
		if (SUCCEEDED(status)) {
			status = scaler->Initialize(frame, width, height, mode);
		}
		return status;
	}

	HRESULT prepare(int scale_w, int scale_h, bool fast_jpeg) {
		IWICBitmapSource *source = frame;
		if (SUCCEEDED(hr) && scale_w > 0 && scale_h > 0 &&
		    (static_cast<UINT>(scale_w) != src_width || static_cast<UINT>(scale_h) != src_height)) {
			// A later display filter cannot undo aliasing introduced by
			// the JPEG reduction. Keep the output buffer size unchanged.
			if (jpeg && !fast_jpeg) {
				hr = scale(scale_w, scale_h, high_quality_cubic);
				if (FAILED(hr)) {
					release_if(scaler);
					scaler = nullptr;
					hr = scale(scale_w, scale_h, WICBitmapInterpolationModeFant);
				}
			} else {
				hr = scale(scale_w, scale_h, WICBitmapInterpolationModeFant);
			}
			if (SUCCEEDED(hr)) {
				source = scaler;
			}
		}

		if (SUCCEEDED(hr)) {
			hr = factory->CreateFormatConverter(&converter);
		}

		WICPixelFormatGUID srcFormat = GUID_WICPixelFormatDontCare;
		if (SUCCEEDED(hr)) {
			hr = source->GetPixelFormat(&srcFormat);
		}

		GUID targetFormat = GUID_WICPixelFormat32bppRGBA;
		if (SUCCEEDED(hr)) {
			BOOL canConvert = FALSE;
			HRESULT canHr = converter->CanConvert(srcFormat, kWICPixelFormat32bppPRGBA, &canConvert);
			if (SUCCEEDED(canHr) && canConvert) {
				targetFormat = kWICPixelFormat32bppPRGBA;
				premultiplied = true;
			}
		}

		if (SUCCEEDED(hr)) {
			hr = converter->Initialize(
				source,
				targetFormat,
				WICBitmapDitherTypeNone,
				nullptr,
				0.0,
				WICBitmapPaletteTypeCustom);
		}
		return hr;
	}

	~nv_wic_source() {
		release_if(converter);
		release_if(scaler);
		release_if(frame);
		release_if(decoder);
		release_if(stream);
		release_if(factory);
		if (co_uninit) {
			CoUninitialize();
		}
	}

	nv_wic_source(const nv_wic_source &) = delete;
	nv_wic_source &operator=(const nv_wic_source &) = delete;
};

nv_wic_info nv_wic_open(const unsigned char *data, size_t len) {
	if (!data || !len || len > UINT32_MAX)
		return {nullptr, 0, 0, 0, static_cast<int>(E_INVALIDARG)};

	auto source = new (std::nothrow) nv_wic_source(data, len);
	if (!source)
		return {nullptr, 0, 0, 0, static_cast<int>(E_OUTOFMEMORY)};
	if (FAILED(source->hr)) {
		int status = static_cast<int>(source->hr);
		delete source;
		return {nullptr, 0, 0, 0, status};
	}
	return {source, static_cast<int>(source->src_width), static_cast<int>(source->src_height),
	        source->jpeg, 0};
}

void nv_wic_close(nv_wic_source *source) {
	delete source;
}

int nv_wic_copy(nv_wic_source *source, int width, int height, int fast_jpeg, unsigned char *dst, size_t size) {
	if (!source || source->converter || width <= 0 || height <= 0 || !dst ||
	    static_cast<UINT>(width) > source->src_width || static_cast<UINT>(height) > source->src_height ||
	    size > UINT32_MAX || static_cast<uint64_t>(width) * height * 4 != size)
		return E_INVALIDARG;

	HRESULT hr = source->prepare(width, height, fast_jpeg != 0);
	if (FAILED(hr))
		return hr;
	UINT w = 0, h = 0;
	hr = source->converter->GetSize(&w, &h);
	if (FAILED(hr))
		return hr;
	if (w != static_cast<UINT>(width) || h != static_cast<UINT>(height))
		return E_UNEXPECTED;

	const UINT dst_stride = w * 4;
	hr = source->converter->CopyPixels(nullptr, dst_stride, static_cast<UINT>(size), dst);
	if (FAILED(hr))
		return hr;

	if (!source->premultiplied) {
		// A converter without PRGBA support produced straight RGBA.
		for (int y = 0; y < height; y++) {
			unsigned char *row = dst + static_cast<size_t>(y) * dst_stride;
			for (int x = 0; x < width; x++) {
				unsigned char *px = row + static_cast<size_t>(x) * 4;
				unsigned int a = px[3];
				if (a != 255) {
					px[0] = static_cast<unsigned char>((px[0] * a + 127) / 255);
					px[1] = static_cast<unsigned char>((px[1] * a + 127) / 255);
					px[2] = static_cast<unsigned char>((px[2] * a + 127) / 255);
				}
			}
		}
	}

	return 0;
}
