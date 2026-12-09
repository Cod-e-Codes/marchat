class Marchat < Formula
  desc "Terminal chat with WebSockets, optional E2E encryption, and plugins"
  homepage "https://github.com/Cod-e-Codes/marchat"
  version "1.3.9"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.9/marchat-v1.3.9-darwin-arm64.zip"
      sha256 "b9eb28756d86a186b975b7356bff36ff43eb9e8b2b194110942b8aa411527fd4"
    end
    on_intel do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.9/marchat-v1.3.9-darwin-amd64.zip"
      sha256 "3b44ecd511d63bbc88ee1af0ab1a11bf8e8992f50ace53f6cf16d283ead1e395"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.9/marchat-v1.3.9-linux-arm64.zip"
      sha256 "061930f00aba62090ce4c4dd5c2488c2656af8e5cab7725016656fb3155d2ee4"
    end
    on_intel do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.9/marchat-v1.3.9-linux-amd64.zip"
      sha256 "f1c656772404c00316ee4b4192191448c1f1362c139c19f7ad6651b766608c21"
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
