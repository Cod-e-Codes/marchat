class Marchat < Formula
  desc "Terminal chat with WebSockets, optional E2E encryption, and plugins"
  homepage "https://github.com/Cod-e-Codes/marchat"
  version "1.3.10"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.10/marchat-v1.3.10-darwin-arm64.zip"
      sha256 "c98d67856772b368ee10ba5e84c311145728ab9cf1094f6c42639451532556ed"
    end
    on_intel do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.10/marchat-v1.3.10-darwin-amd64.zip"
      sha256 "70074d8e4bea03b940c276de1234e863ae9f94a7d5e6312391d0d4f46b4f6d11"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.10/marchat-v1.3.10-linux-arm64.zip"
      sha256 "38d3c1ba494dae723f9f16857f9f1834d578fdc7022a0a8b65e1089a88f65435"
    end
    on_intel do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.10/marchat-v1.3.10-linux-amd64.zip"
      sha256 "9ee37cf4a2e9b06f37fb7663903bf9ba1d25fdd06fddd846447d0c59e61a3811"
    end
  end

  def install
    if OS.mac?
      if Hardware::CPU.arm?
        bin.install "marchat-client-darwin-arm64" => "marchat-client"
        bin.install "marchat-server-darwin-arm64" => "marchat-server"
      else
        bin.install "marchat-client-darwin-amd64" => "marchat-client"
        bin.install "marchat-server-darwin-amd64" => "marchat-server"
      end
    elsif OS.linux?
      if Hardware::CPU.arm?
        bin.install "marchat-client-linux-arm64" => "marchat-client"
        bin.install "marchat-server-linux-arm64" => "marchat-server"
      else
        bin.install "marchat-client-linux-amd64" => "marchat-client"
        bin.install "marchat-server-linux-amd64" => "marchat-server"
      end
    end
  end

  test do
    ENV["MARCHAT_DOCTOR_NO_NETWORK"] = "1"
    system "#{bin}/marchat-client", "-doctor-json"
  end
end
